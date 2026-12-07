//! A node's silence and a deployment's wait count from no earlier than when this process started ([`heard_since`]).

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
use crate::join::{self, json_line};
use crate::placement::PlacementError;
use crate::servers::Server;
use crate::service::{CredentialsError, VariablesError};
use crate::store::{self, Store};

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

pub const NODE_SEEN_EVERY: Duration = Duration::from_secs(15);

/// Every node's container subnet lies in this range.
const CONTAINERS: &str = "10.0.0.0/8";

/// Replica 0 is the only one for now.
pub fn key(service_id: Uuid) -> String {
    format!("svc-{service_id}-0")
}

fn service_of(key: &str) -> Option<Uuid> {
    let rest = key.strip_prefix("svc-")?;
    let (id, _) = rest.rsplit_once('-')?;
    id.parse().ok()
}

pub fn routes() -> Router<AppState> {
    Router::new()
        .route(DESIRED_PATH, get(desired))
        .route(REPORTS_PATH, post(reports))
        .merge(volumes::routes())
}

async fn desired(State(state): State<AppState>, headers: HeaderMap) -> Response {
    let server = match join::server_for(&headers, &state.store).await {
        Ok(Some(server)) => server,
        Ok(None) => return StatusCode::UNAUTHORIZED.into_response(),
        Err(err) => return ApiError::internal(err).into_response(),
    };
    let desired = match desired_for(&state.store, &state.vault, &server, state.started).await {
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

/// Takes the write lock only when there is something to note, so a node that polls often doesn't.
async fn fetched(store: &Store, server: &Server, now: OffsetDateTime) -> Result<(), sqlx::Error> {
    if seen_cutoff(server, now).is_none() {
        return Ok(());
    }
    let mut tx = store.write().await?;
    node_seen(&mut tx, server, now).await?;
    tx.commit().await
}

fn seen_cutoff(server: &Server, now: OffsetDateTime) -> Option<OffsetDateTime> {
    let cutoff = time::Duration::try_from(NODE_SEEN_EVERY)
        .ok()
        .and_then(|every| now.checked_sub(every))?;
    server
        .node_seen_at
        .is_none_or(|seen| seen <= cutoff)
        .then_some(cutoff)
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

fn heard_since(
    seen: Option<OffsetDateTime>,
    started: Started,
    window: Duration,
) -> Option<OffsetDateTime> {
    seen.map(|seen| started.floor(seen, window))
}

/// Uses the snapshot agent's default interval, since meridian-node polls on its own clock.
fn node_heard(node_seen_at: Option<OffsetDateTime>, now: OffsetDateTime, started: Started) -> bool {
    let window = ingest::stale_after(None);
    node_seen_at.is_some()
        && !ingest::stale_at(heard_since(node_seen_at, started, window), None, now)
}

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
