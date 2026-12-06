//! Desired state. `GET /agent/desired` tells a server, by its agent token,
//! what it should run: its container subnet, the Cloudflare tunnel's token, the routes,
//! the private names' copies on other nodes, a unit for each service that
//! targets it with its variables opened, and what to remove, with its
//! revision as the ETag so an unchanged answer is a 304.
//! `POST /agent/reports` keeps how each unit went and settles deployments;
//! [`sweep`], on the scheduler, settles the ones no report moves. Each
//! fetch and each report is noted in `servers.node_seen_at`, at most every
//! [`NODE_SEEN_EVERY`]: a deployment waits only for the nodes whose
//! meridian-node is fetching or reporting, or busy deploying.
//!
//! No node reaches Meridian while it is down, and each comes back on its
//! own clock, so a node's silence, and a deployment's wait, count from no
//! earlier than when this process started ([`heard_since`]).
//!
//! A service with a volume that moves to another node takes its data along,
//! through Meridian (see `volumes`).
//!
//! Routes: all in [`routes`], outside `openapi.yaml`. The bodies are
//! `meridian_proto::node`'s.

mod report;
mod state;
mod volumes;

use std::net::{IpAddr, Ipv4Addr};
use std::time::Duration;
use uuid::Uuid;

use axum::body::{self, Body};
use axum::extract::State;
use axum::http::{HeaderMap, StatusCode, header};
use axum::response::{IntoResponse, Response};
use axum::routing::{get, post};
use axum::{Json, Router};
use meridian_proto::node::{self, DESIRED_PATH, MAX_REPORT_BYTES, REPORTS_PATH, Report};
use meridian_proto::runtime::report as chain;
use serde::Serialize;
use sqlx::{PgConnection, PgExecutor};
use time::OffsetDateTime;

use crate::api::{ApiError, AppState};
use crate::cloudflare;
use crate::ingest;
use crate::join::{self, JoinError, json_line};
use crate::placement::PlacementError;
use crate::servers::Server;
use crate::service::{CredentialsError, VariablesError};
use crate::store::{self, Store};

pub use self::report::{SWEEP_EVERY, ran_on, record, sweep};
pub use self::state::desired_for;

#[derive(Debug, thiserror::Error)]
pub enum DesiredError {
    #[error("deployment {0}: its variables need MERIDIAN_SECRETS_KEY")]
    NoVault(Uuid),
    #[error("deployment {0}: its settings don't fit a unit")]
    Settings(Uuid),
    #[error("desired state")]
    Variables(#[from] VariablesError),
    #[error("desired state")]
    Credentials(#[from] CredentialsError),
    #[error("desired state")]
    Join(#[from] JoinError),
    #[error("desired state")]
    Tunnel(#[from] cloudflare::CloudflareError),
    #[error("desired state")]
    Placement(#[from] PlacementError),
    #[error("desired state")]
    Store(#[from] sqlx::Error),
}

/// How often a server's `node_seen_at` is written at most, however often
/// its meridian-node fetches.
pub const NODE_SEEN_EVERY: Duration = Duration::from_secs(15);

/// Every node's container subnet lies in this range: the addresses
/// [`meridian_proto::node::Desired::internal`] may name.
const CONTAINERS: &str = "10.211.0.0/16";

/// A service's unit key: replica 0 is the only one for now.
pub fn key(service_id: Uuid) -> String {
    format!("svc-{service_id}-0")
}

/// The service a unit key names: `svc-<id>-0`.
fn service_of(key: &str) -> Option<Uuid> {
    let rest = key.strip_prefix("svc-")?;
    let (id, _) = rest.rsplit_once('-')?;
    id.parse().ok()
}

/// `GET /agent/desired`, `POST /agent/reports`, and a moving volume's
/// `/agent/volumes/{id}`.
pub fn routes() -> Router<AppState> {
    Router::new()
        .route(DESIRED_PATH, get(desired))
        .route(REPORTS_PATH, post(reports))
        .merge(volumes::routes())
}

/// The server's desired state, with its revision as the ETag, and 304 when
/// the node already has it. 401 for a token of no live server.
async fn desired(State(state): State<AppState>, headers: HeaderMap) -> Response {
    let server = match join::server_for(&headers, &state.store).await {
        Ok(Some(server)) => server,
        Ok(None) => return StatusCode::UNAUTHORIZED.into_response(),
        Err(err) => return ApiError::internal(err).into_response(),
    };
    let desired =
        match desired_for(&state.store, state.vault.as_ref(), &server, state.started).await {
            Ok(Some(desired)) => desired,
            Ok(None) => return StatusCode::UNAUTHORIZED.into_response(),
            Err(err) => return ApiError::internal(err).into_response(),
        };
    if let Err(err) = fetched(&state.store, &server, store::now()).await {
        tracing::warn!(
            server_id = %server.id,
            error = chain(&err),
            "desired state: couldn't note the node's fetch"
        );
    }
    let etag = node::etag(&desired.revision);
    let unchanged = headers
        .get(header::IF_NONE_MATCH)
        .is_some_and(|v| v.as_bytes() == etag.as_bytes());
    let mut response = if unchanged {
        StatusCode::NOT_MODIFIED.into_response()
    } else {
        Json(desired).into_response()
    };
    if let Ok(value) = etag.parse() {
        response.headers_mut().insert(header::ETAG, value);
    }
    response
}

/// Notes that `server`'s meridian-node fetched its desired state at `now`
/// (see [`node_seen`]), taking the write lock only when there is something
/// to note, so a node that polls often doesn't take it on every poll.
async fn fetched(store: &Store, server: &Server, now: OffsetDateTime) -> Result<(), sqlx::Error> {
    if seen_cutoff(server, now).is_none() {
        return Ok(());
    }
    let mut tx = store.write().await?;
    node_seen(&mut tx, server, now).await?;
    tx.commit().await
}

/// The time before which `server`'s meridian-node is noted as seen again:
/// [`NODE_SEEN_EVERY`] before `now`. `None` when it was noted since.
fn seen_cutoff(server: &Server, now: OffsetDateTime) -> Option<OffsetDateTime> {
    let cutoff = time::Duration::try_from(NODE_SEEN_EVERY)
        .ok()
        .and_then(|every| now.checked_sub(every))?;
    server
        .node_seen_at
        .is_none_or(|seen| seen <= cutoff)
        .then_some(cutoff)
}

/// When this process started, and the last word it had from any server
/// before: the floor under every server's silence after a restart.
#[derive(Clone, Copy, Debug)]
pub struct Started {
    /// When this process started serving, its store migrated.
    pub at: OffsetDateTime,
    /// The newest `node_seen_at` or `last_seen_at` of any server when it
    /// started: about when the Meridian before it went down. None on a
    /// fleet never heard from.
    last_word: Option<OffsetDateTime>,
}

impl Started {
    /// Now, after the Meridian before this one last heard from the fleet.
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

    /// The oldest word from a server that still gets the floor, for a
    /// signal that goes stale after `window`: one that was fresh when the
    /// fleet last reached Meridian was alive when Meridian went down. A
    /// server already quiet then was gone, and the restart doesn't bring it
    /// back.
    pub fn alive_from(self, window: Duration) -> OffsetDateTime {
        self.last_word.map_or(self.at, |word| word - window)
    }

    /// When a signal last heard at `seen`, which goes stale after `window`,
    /// is counted as silent from: for a server alive when Meridian went
    /// down, never before [`Started::at`]. No node reaches a Meridian that
    /// is down, and each comes back on its own clock (a snapshot agent only
    /// after its backoff, minutes later), so silence while Meridian was down
    /// says nothing of the node.
    fn floor(self, seen: OffsetDateTime, window: Duration) -> OffsetDateTime {
        if seen >= self.alive_from(window) {
            seen.max(self.at)
        } else {
            seen
        }
    }
}

/// When a server last heard from at `seen`, by a signal that goes stale
/// after `window`, is counted as silent from (see [`Started::floor`]). None
/// while it was never heard from.
fn heard_since(
    seen: Option<OffsetDateTime>,
    started: Started,
    window: Duration,
) -> Option<OffsetDateTime> {
    seen.map(|seen| started.floor(seen, window))
}

/// Whether a meridian-node last heard from at `node_seen_at` (a fetch or a
/// report) still is: within the window a server's silence goes stale after
/// (`ingest::stale_after`, at the snapshot agent's default interval, since
/// meridian-node polls on its own clock), counted from [`heard_since`].
fn node_heard(node_seen_at: Option<OffsetDateTime>, now: OffsetDateTime, started: Started) -> bool {
    let window = ingest::stale_after(None);
    node_seen_at.is_some()
        && !ingest::stale_at(heard_since(node_seen_at, started, window), None, now)
}

/// Notes in `servers.node_seen_at` that `server`'s meridian-node was heard
/// from at `now`, unless it was noted less than [`NODE_SEEN_EVERY`] ago.
/// Pass a write transaction.
async fn node_seen(
    conn: &mut PgConnection,
    server: &Server,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let Some(cutoff) = seen_cutoff(server, now) else {
        return Ok(());
    };
    sqlx::query(
        "UPDATE servers SET node_seen_at = $1
         WHERE id = $2 AND (node_seen_at IS NULL OR node_seen_at <= $3)",
    )
    .bind(now)
    .bind(server.id)
    .bind(cutoff)
    .execute(conn)
    .await
    .map(drop)
}

/// Keeps a node's report: 204, or 400 `{"errors": ["…"]}` when it can't be
/// read.
async fn reports(State(state): State<AppState>, headers: HeaderMap, body: Body) -> Response {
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
    match record(&state.store, &server, &report, store::now(), state.started).await {
        Ok(moved) => {
            if moved {
                state.live.changed();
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

/// A refusal as the agents' endpoints put it: `{"errors": ["…"]}`.
fn refuse(status: StatusCode, message: &str) -> Response {
    json_line(status, &Problems { errors: [message] })
}

fn failed(what: &'static str, err: &(dyn std::error::Error + 'static)) -> Response {
    tracing::error!(error = chain(err), "{what}");
    refuse(StatusCode::INTERNAL_SERVER_ERROR, "Something went wrong.")
}

/// Whether the IPv4 prefix `subnet`, such as `10.211.2.0/24`, holds `ip`.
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
