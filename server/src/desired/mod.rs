//! A node's silence and a deployment's wait count from no earlier than when this process started ([`heard_since`]).

mod control;
mod mesh;
mod report;
mod state;
mod volumes;

use std::net::{IpAddr, Ipv4Addr};
use std::time::Duration;
use uuid::Uuid;

use axum::body::{self, Body};
use axum::extract::State;
use axum::http::{HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use axum::routing::{get, post};
use axum::{Json, Router};
use meridian_proto::node::control::CONTROL_PATH;
use meridian_proto::node::{MAX_REPORT_BYTES, NODE_PATH, Placed, REPORTS_PATH, Report};
use meridian_proto::runtime::report as chain;
use serde::Serialize;
use sqlx::PgExecutor;
use time::OffsetDateTime;

use crate::api::AppState;
use crate::cloudflare;
use crate::ingest;
use crate::join::{self, json_line};
use crate::live::Topic;
use crate::placement::PlacementError;
use crate::service::{CredentialsError, VariablesError};
use crate::store;

pub use self::report::{SWEEP_EVERY, ran_on, ran_on_all, record, sweep};
pub use self::state::desired_for;

#[derive(Debug, thiserror::Error)]
pub enum DesiredError {
    #[error("deployment {0}: its settings don't fit a unit")]
    Settings(Uuid),
    #[error("desired state")]
    Variables(#[from] VariablesError),
    #[error("desired state")]
    Credentials(#[from] CredentialsError),
    #[error("desired state")]
    Tunnel(#[from] cloudflare::CloudflareError),
    #[error("desired state")]
    Placement(#[from] PlacementError),
    #[error("desired state")]
    Store(#[from] sqlx::Error),
}

/// Every node's container subnet lies in this range.
const CONTAINERS: &str = "10.0.0.0/8";

/// Replica 0 is the only one for now.
pub fn key(service_id: Uuid) -> String {
    format!("svc-{service_id}-0")
}

pub fn service_of(key: &str) -> Option<Uuid> {
    let rest = key.strip_prefix("svc-")?;
    let (id, _) = rest.rsplit_once('-')?;
    id.parse().ok()
}

pub fn routes() -> Router<AppState> {
    Router::new()
        .route(CONTROL_PATH, get(control::serve))
        .route(NODE_PATH, get(node).put(enter_mesh))
        .route(REPORTS_PATH, post(reports))
        .merge(volumes::routes())
}

async fn node(State(state): State<AppState>, headers: HeaderMap) -> Response {
    match join::server_for(&headers, &state.store).await {
        Ok(Some(server)) => Json(Placed {
            server: server.id,
            subnet: server.node_index.map(join::subnet),
            address: server.mesh_address(),
        })
        .into_response(),
        Ok(None) => StatusCode::UNAUTHORIZED.into_response(),
        Err(err) => failed("node: token check failed", &err),
    }
}

/// The installer says the server's mesh key and endpoints, and learns its mesh address.
async fn enter_mesh(
    State(state): State<AppState>,
    join::Peer(peer): join::Peer,
    headers: HeaderMap,
    body: Body,
) -> Response {
    let server = match join::server_for(&headers, &state.store).await {
        Ok(Some(server)) => server,
        Ok(None) => return StatusCode::UNAUTHORIZED.into_response(),
        Err(err) => return failed("node: token check failed", &err),
    };
    let body = body::to_bytes(body, MAX_REPORT_BYTES)
        .await
        .unwrap_or_default();
    let Ok(identity) = serde_json::from_slice::<meridian_proto::node::mesh::Identity>(&body) else {
        return refuse(
            StatusCode::BAD_REQUEST,
            "The mesh identity couldn't be read.",
        );
    };
    let seen = join::client_ip(&headers, peer);
    match join::enter_mesh(&state.store, &server, &identity, seen, store::now()).await {
        Ok(placed) => {
            state.live.publish(state.server_topics(server.id));
            Json(placed).into_response()
        }
        Err(err @ join::JoinError::Invalid(_)) => refuse(StatusCode::BAD_REQUEST, &err.to_string()),
        Err(err @ (join::JoinError::Taken | join::JoinError::Full)) => {
            refuse(StatusCode::CONFLICT, &err.to_string())
        }
        Err(err) => failed("node: enter the mesh", &err),
    }
}

#[derive(Clone, Copy, Debug)]
pub struct Started {
    pub at: OffsetDateTime,
    /// About when the Meridian before this one went down.
    last_word: Option<OffsetDateTime>,
}

impl Started {
    pub async fn now(db: impl PgExecutor<'_>) -> Result<Self, sqlx::Error> {
        let last_word = sqlx::query_scalar::<_, Option<OffsetDateTime>>(
            "SELECT MAX(GREATEST(node_seen_at, last_seen_at)) FROM servers WHERE deleted_at IS NULL",
        )
        .fetch_one(db)
        .await?;
        Ok(Self {
            at: store::now(),
            last_word,
        })
    }

    /// A server already quiet when Meridian went down was gone; the restart doesn't bring it back.
    pub fn alive_from(self, window: Duration) -> OffsetDateTime {
        self.last_word.map_or(self.at, |word| word - window)
    }

    /// No node reaches a Meridian that is down, so silence then says nothing of the node.
    fn floor(self, seen: OffsetDateTime, window: Duration) -> OffsetDateTime {
        if seen >= self.alive_from(window) {
            seen.max(self.at)
        } else {
            seen
        }
    }
}

pub(crate) fn heard_since(
    seen: Option<OffsetDateTime>,
    started: Started,
    window: Duration,
) -> Option<OffsetDateTime> {
    seen.map(|seen| started.floor(seen, window))
}

/// How long a whole server must be silent before its services move to another node.
pub(crate) const DEAD_AFTER: Duration = Duration::from_mins(5);

/// Whether neither the server's agent nor its meridian-node has spoken for [`DEAD_AFTER`], with
/// Meridian up to hear them. A server never heard is not dead: it never ran anything.
pub(crate) fn dead(
    agent: Option<OffsetDateTime>,
    node: Option<OffsetDateTime>,
    now: OffsetDateTime,
    started: Started,
) -> bool {
    let Ok(quiet) = time::Duration::try_from(DEAD_AFTER) else {
        return false;
    };
    let silent = |seen: Option<OffsetDateTime>| {
        heard_since(seen, started, DEAD_AFTER).is_none_or(|seen| now - seen >= quiet)
    };
    (agent.is_some() || node.is_some()) && silent(agent) && silent(node)
}

/// Uses the snapshot agent's default interval, since meridian-node polls on its own clock.
pub(crate) fn node_heard(
    node_seen_at: Option<OffsetDateTime>,
    now: OffsetDateTime,
    started: Started,
) -> bool {
    let window = ingest::stale_after(None);
    node_seen_at.is_some()
        && !ingest::stale_at(heard_since(node_seen_at, started, window), None, now)
}

async fn reports(
    State(state): State<AppState>,
    join::Peer(peer): join::Peer,
    headers: HeaderMap,
    body: Body,
) -> Response {
    let server = match join::server_for(&headers, &state.store).await {
        Ok(Some(server)) => server,
        Ok(None) => return StatusCode::UNAUTHORIZED.into_response(),
        Err(err) => return failed("reports: token check failed", &err),
    };
    let body = body::to_bytes(body, MAX_REPORT_BYTES)
        .await
        .unwrap_or_default();
    let Some(Ok(report)) = serde_json::Deserializer::from_slice(&body)
        .into_iter::<Report>()
        .next()
    else {
        return refuse(StatusCode::BAD_REQUEST, "The report couldn't be read.");
    };
    let seen = join::client_ip(&headers, peer);
    match record(
        &state.store,
        &server,
        &state.world.now(),
        &report,
        seen,
        store::now(),
        state.started,
    )
    .await
    {
        Ok(moved) => {
            // Units are in the feed; this is the server's own row and its connectors.
            if moved {
                state
                    .live
                    .publish([Topic::Server(server.id), Topic::Fleet, Topic::Settings]);
                // A connector that came or went may move where domains point.
                state.live.kick_cloudflare();
            }
            StatusCode::NO_CONTENT.into_response()
        }
        Err(err) => failed("reports: record", &err),
    }
}

#[derive(Serialize)]
struct Problems<'a> {
    errors: [&'a str; 1],
}

fn refuse(status: StatusCode, message: &str) -> Response {
    json_line(status, &Problems { errors: [message] })
}

fn failed(what: &'static str, err: &(dyn std::error::Error + 'static)) -> Response {
    tracing::error!(error = chain(err), "{what}");
    refuse(StatusCode::INTERNAL_SERVER_ERROR, "Something went wrong.")
}

fn contains(subnet: &str, ip: IpAddr) -> bool {
    let IpAddr::V4(ip) = ip else { return false };
    let Some((network, bits)) = subnet.split_once('/') else {
        return false;
    };
    let (Ok(network), Ok(bits)) = (network.parse::<Ipv4Addr>(), bits.parse::<u32>()) else {
        return false;
    };
    if bits > 32 {
        return false;
    }
    let mask = u32::MAX.checked_shl(32 - bits).unwrap_or(0);
    u32::from(ip) & mask == u32::from(network) & mask
}

#[cfg(test)]
mod tests {
    use super::*;

    fn at(minutes: i64) -> OffsetDateTime {
        OffsetDateTime::UNIX_EPOCH + time::Duration::minutes(minutes)
    }

    /// Meridian up since long before.
    fn up() -> Started {
        Started {
            at: at(0),
            last_word: None,
        }
    }

    #[test]
    fn a_server_quiet_for_a_moment_is_not_dead() {
        assert!(!dead(Some(at(100)), Some(at(100)), at(103), up()));
    }

    #[test]
    fn a_server_quiet_for_long_is_dead() {
        assert!(dead(Some(at(100)), Some(at(100)), at(106), up()));
    }

    #[test]
    fn a_server_whose_agent_still_speaks_is_not_dead() {
        assert!(!dead(Some(at(105)), Some(at(90)), at(106), up()));
        assert!(!dead(Some(at(90)), Some(at(105)), at(106), up()));
    }

    #[test]
    fn a_server_never_heard_is_not_dead() {
        assert!(!dead(None, None, at(106), up()));
    }

    /// Nodes can't reach a Meridian that is down: silence then says nothing of them.
    #[test]
    fn a_server_live_when_meridian_went_down_is_not_dead_soon_after_it_is_back() {
        let back = Started {
            at: at(120),
            last_word: Some(at(100)),
        };
        assert!(!dead(Some(at(100)), Some(at(100)), at(122), back));
        assert!(dead(Some(at(100)), Some(at(100)), at(126), back));
    }
}
