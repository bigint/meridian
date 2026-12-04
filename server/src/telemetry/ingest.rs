//! `POST /agent/telemetry?table=<table>`: one table's batch of rows from an
//! agent, gzipped NDJSON, stamped with the agent's server and inserted into
//! ClickHouse. The batch id in `X-Meridian-Batch` makes a retry a no-op.
//! Every refusal carries a code the agent acts on (`meridian-proto`'s
//! `TelemetryCode`): retry later, drop the batch, or stop collecting.

use std::io::Read as _;
use std::sync::Arc;
use std::time::Duration;

use axum::Json;
use axum::body::Body;
use axum::extract::{Extension, RawQuery, State};
use axum::http::{HeaderMap, HeaderValue, StatusCode, header};
use axum::response::{IntoResponse, Response};
use bytes::Bytes;
use flate2::read::GzDecoder;
use http_body_util::{BodyExt as _, LengthLimitError, Limited};
use meridian_proto::agent::telemetry::{
    BATCH_HEADER, MACHINE_HEADER, MAX_BATCH_ID_BYTES, MAX_TELEMETRY_BYTES, SKIPPED_HEADER, Table,
    TelemetryCode, TelemetryRefusal,
};

use super::limit::Budget;
use super::resolve::Resolver;
use super::rows::{Convert, ConvertError};
use crate::agents::{self, AgentToken};
use crate::api::AppState;
use crate::clickhouse::ClickHouseError;
use crate::report::report;

/// What the endpoint keeps between requests: each server's byte budget and
/// the ids it has looked up.
#[derive(Debug, Default)]
pub struct Ingest {
    budget: Budget,
    resolver: Resolver,
}

/// How long an agent waits before sending again while history is down, and
/// while its server isn't known yet.
const RETRY_DOWN: u64 = 10;
const RETRY_UNKNOWN: u64 = 15;

/// Why a request can't be taken, as the agent hears it.
enum Refusal {
    /// A status and no body: 401 for a bad token, 500 for a failure here.
    Empty(StatusCode),
    /// 429 with how long to wait.
    Busy(Duration),
    /// A status, a code, and how long to wait when it is worth retrying.
    Code(StatusCode, TelemetryCode, Option<u64>),
}

impl IntoResponse for Refusal {
    fn into_response(self) -> Response {
        match self {
            Self::Empty(status) => status.into_response(),
            Self::Busy(wait) => {
                let secs = (wait.as_secs() + 1).max(1);
                (StatusCode::TOO_MANY_REQUESTS, [(header::RETRY_AFTER, secs)]).into_response()
            }
            Self::Code(status, code, retry) => {
                let mut response = (status, Json(TelemetryRefusal { code })).into_response();
                if let Some(secs) = retry {
                    response
                        .headers_mut()
                        .insert(header::RETRY_AFTER, HeaderValue::from(secs));
                }
                response
            }
        }
    }
}

impl Refusal {
    fn code(status: StatusCode, code: TelemetryCode) -> Self {
        Self::Code(status, code, None)
    }

    fn bad_body() -> Self {
        Self::code(StatusCode::BAD_REQUEST, TelemetryCode::BadBody)
    }

    fn unavailable() -> Self {
        Self::Code(
            StatusCode::SERVICE_UNAVAILABLE,
            TelemetryCode::HistoryUnavailable,
            Some(RETRY_DOWN),
        )
    }

    /// A failure here, logged: the agent retries.
    fn failed(what: &'static str, err: &(dyn std::error::Error + 'static)) -> Self {
        tracing::error!(error = report(err), "{what}");
        Self::Empty(StatusCode::INTERNAL_SERVER_ERROR)
    }
}

/// The handler.
pub async fn receive(
    State(state): State<AppState>,
    Extension(ingest): Extension<Arc<Ingest>>,
    RawQuery(query): RawQuery,
    headers: HeaderMap,
    body: Body,
) -> Response {
    match take(&state, &ingest, query.as_deref(), &headers, body).await {
        Ok(0) => StatusCode::NO_CONTENT.into_response(),
        Ok(skipped) => (StatusCode::NO_CONTENT, [(SKIPPED_HEADER, skipped)]).into_response(),
        Err(refusal) => refusal.into_response(),
    }
}

/// Takes a batch and returns how many rows it skipped as invalid.
async fn take(
    state: &AppState,
    ingest: &Ingest,
    query: Option<&str>,
    headers: &HeaderMap,
    body: Body,
) -> Result<usize, Refusal> {
    let token = bearer(headers).ok_or(Refusal::Empty(StatusCode::UNAUTHORIZED))?;
    let token = agents::find(state.store.read(), token)
        .await
        .map_err(|e| Refusal::failed("telemetry token check failed", &e))?
        .ok_or(Refusal::Empty(StatusCode::UNAUTHORIZED))?;
    let machine = header_str(headers, MACHINE_HEADER).trim();
    let server = server_for(state, &token, machine)
        .await
        .map_err(|e| Refusal::failed("telemetry server lookup failed", &e))??;

    if !state.clickhouse.connected() {
        return Err(Refusal::code(
            StatusCode::CONFLICT,
            TelemetryCode::HistoryOff,
        ));
    }
    if !state.clickhouse.ready() {
        return Err(Refusal::unavailable());
    }
    let table = form_value(query, "table")
        .and_then(|t| t.parse::<Table>().ok())
        .ok_or(Refusal::code(
            StatusCode::BAD_REQUEST,
            TelemetryCode::BadTable,
        ))?;
    let batch = header_str(headers, BATCH_HEADER);
    if !batch_id(batch) {
        return Err(Refusal::code(
            StatusCode::BAD_REQUEST,
            TelemetryCode::BadBatch,
        ));
    }

    // What the request says it carries is charged before any of it is
    // read, and the rest once it is unpacked.
    let declared = headers
        .get(header::CONTENT_LENGTH)
        .and_then(|v| v.to_str().ok())
        .and_then(|v| v.trim().parse::<usize>().ok())
        .unwrap_or(0)
        .min(MAX_TELEMETRY_BYTES);
    ingest
        .budget
        .take(server, declared)
        .map_err(Refusal::Busy)?;
    let body = read_body(headers, body).await?;
    ingest
        .budget
        .take(server, body.len().saturating_sub(declared))
        .map_err(Refusal::Busy)?;

    let convert = Convert {
        server,
        store: &state.store,
        resolver: &ingest.resolver,
    };
    let converted = match table {
        Table::HostMetrics => convert.hosts(&body),
        Table::ContainerMetrics => convert.containers(&body).await,
        Table::Logs => convert.logs(&body).await,
        Table::Http => convert.requests(&body).await,
    };
    let converted = match converted {
        Ok(converted) => converted,
        Err(ConvertError::NotNdjson) => return Err(Refusal::bad_body()),
        Err(err) => {
            tracing::error!(table = %table, error = report(&err), "telemetry rows failed");
            return Err(Refusal::Empty(StatusCode::INTERNAL_SERVER_ERROR));
        }
    };
    if converted.skipped > 0 {
        tracing::debug!(table = %table, rows = converted.skipped, "telemetry rows skipped");
    }
    if !converted.rows.is_empty() {
        let dedup = format!("{table}:{server}:{batch}");
        if let Err(err) = state
            .clickhouse
            .insert(table.as_str(), &dedup, Bytes::from(converted.rows))
            .await
        {
            return Err(insert_failed(table, &err));
        }
    }
    Ok(converted.skipped)
}

/// The server a request's rows belong to: the token's own, else, for a
/// fleet token, the server with the machine id the agent sent. While there
/// is none yet the agent keeps the batch (503): its next snapshot registers
/// the server. A machine that is another server's, or a deleted server, is
/// refused (403).
async fn server_for(
    state: &AppState,
    token: &AgentToken,
    machine: &str,
) -> Result<Result<i64, Refusal>, sqlx::Error> {
    let unknown = || {
        Refusal::Code(
            StatusCode::SERVICE_UNAVAILABLE,
            TelemetryCode::ServerUnknown,
            Some(RETRY_UNKNOWN),
        )
    };
    let wrong = || Refusal::code(StatusCode::FORBIDDEN, TelemetryCode::WrongServer);
    let db = state.store.read();
    if let Some(id) = token.server_id {
        let Some(server) = crate::servers::get(db, id).await? else {
            return Ok(Err(unknown()));
        };
        let other_machine =
            !machine.is_empty() && server.machine_id.as_deref().is_some_and(|m| m != machine);
        if server.deleted_at.is_some() || other_machine {
            return Ok(Err(wrong()));
        }
        return Ok(Ok(server.id));
    }
    if !token.fleet || machine.is_empty() || machine.len() > 128 {
        // An ordinary token the first snapshot hasn't bound yet.
        return Ok(Err(unknown()));
    }
    let Some(server) = sqlx::query!(
        r#"SELECT id AS "id!", deleted_at IS NOT NULL AS "deleted!: bool"
           FROM servers WHERE machine_id = $1"#,
        machine
    )
    .fetch_optional(db)
    .await?
    else {
        return Ok(Err(unknown()));
    };
    if server.deleted {
        return Ok(Err(wrong()));
    }
    let own = sqlx::query_scalar!(
        "SELECT COUNT(*) AS \"count!\" FROM agent_tokens WHERE server_id = $1 AND revoked_at IS NULL",
        server.id
    )
    .fetch_one(db)
    .await?;
    if own > 0 {
        // It has a token of its own.
        return Ok(Err(wrong()));
    }
    Ok(Ok(server.id))
}

/// How a failed insert is answered.
fn insert_failed(table: Table, err: &ClickHouseError) -> Refusal {
    match err.root() {
        ClickHouseError::NotConnected => {
            Refusal::code(StatusCode::CONFLICT, TelemetryCode::HistoryOff)
        }
        ClickHouseError::Unavailable => Refusal::unavailable(),
        _ if err.is_refused() => {
            // ClickHouse took the request and refused its rows: retrying
            // can't help, so the agent drops the batch.
            tracing::warn!(table = %table, error = report(err), "telemetry rows refused");
            Refusal::bad_body()
        }
        _ => {
            // ClickHouse didn't answer: the agent retries.
            tracing::warn!(table = %table, error = report(err), "telemetry insert failed");
            Refusal::unavailable()
        }
    }
}

/// The body, unpacked when gzipped, at most [`MAX_TELEMETRY_BYTES`] either
/// way.
async fn read_body(headers: &HeaderMap, body: Body) -> Result<Vec<u8>, Refusal> {
    let too_large = || Refusal::code(StatusCode::PAYLOAD_TOO_LARGE, TelemetryCode::TooLarge);
    let raw = match Limited::new(body, MAX_TELEMETRY_BYTES).collect().await {
        Ok(collected) => collected.to_bytes(),
        Err(err) if err.is::<LengthLimitError>() => return Err(too_large()),
        Err(_) => return Err(Refusal::bad_body()),
    };
    let gzipped = header_str(headers, header::CONTENT_ENCODING.as_str())
        .trim()
        .eq_ignore_ascii_case("gzip");
    if !gzipped {
        return Ok(raw.to_vec());
    }
    // Unpacking is CPU work: off the async threads.
    let unpacked = tokio::task::spawn_blocking(move || {
        let limit = u64::try_from(MAX_TELEMETRY_BYTES).unwrap_or(u64::MAX) + 1;
        let mut out = Vec::new();
        GzDecoder::new(raw.as_ref())
            .take(limit)
            .read_to_end(&mut out)
            .map(|_| out)
    })
    .await;
    match unpacked {
        Ok(Ok(body)) if body.len() > MAX_TELEMETRY_BYTES => Err(too_large()),
        Ok(Ok(body)) => Ok(body),
        Ok(Err(_)) => Err(Refusal::bad_body()),
        Err(err) => Err(Refusal::failed("telemetry: unpack the body", &err)),
    }
}

/// The bearer token of `Authorization`, the scheme in any case.
fn bearer(headers: &HeaderMap) -> Option<&str> {
    let value = headers.get(header::AUTHORIZATION)?.to_str().ok()?;
    let (scheme, token) = value.split_once(' ').unwrap_or((value, ""));
    scheme
        .eq_ignore_ascii_case("bearer")
        .then_some(token.trim())
}

fn header_str<'a>(headers: &'a HeaderMap, name: &str) -> &'a str {
    headers
        .get(name)
        .and_then(|v| v.to_str().ok())
        .unwrap_or_default()
}

/// The first value of `name` in a query string.
fn form_value(query: Option<&str>, name: &str) -> Option<String> {
    url::form_urlencoded::parse(query?.as_bytes())
        .find(|(key, _)| key == name)
        .map(|(_, value)| value.into_owned())
}

/// Whether `id` is a batch id: 1 to 64 letters, digits, dashes and
/// underscores.
fn batch_id(id: &str) -> bool {
    !id.is_empty()
        && id.len() <= MAX_BATCH_ID_BYTES
        && id
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
}
