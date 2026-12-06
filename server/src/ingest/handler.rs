//! `POST /agent/snapshots`: authenticate, read, check, queue, and answer
//! fast. The queue's task does the writing.
//!
//! Answers: 202, 401 or 413 with no body; 400 (not JSON) or 422 (not a
//! snapshot, or one refused) with `{"errors": ["…"]}`; 429 with
//! `Retry-After` when the sender is past its limit or the queue is full. A
//! body may be gzipped (`Content-Encoding: gzip`).

use std::io::Read as _;
use std::time::Duration;

use axum::body::{Body, Bytes, to_bytes};
use axum::extract::State;
use axum::http::{HeaderMap, HeaderValue, StatusCode, header};
use axum::response::{IntoResponse, Response};
use flate2::read::GzDecoder;
use meridian_proto::agent::snapshot::MAX_SNAPSHOT_BYTES;
use meridian_proto::runtime::report;
use serde::Serialize;

use super::limit::{FLEET_CEILING, PER_SENDER, WINDOW};
use super::snapshot::{Snapshot, Unreadable};
use super::{Job, check};
use crate::agents;
use crate::api::AppState;
use crate::join::{bearer, json_line};

/// What a full queue tells the agent to wait.
const QUEUE_RETRY_AFTER: Duration = Duration::from_secs(15);

#[derive(Serialize)]
struct Problems {
    errors: Vec<String>,
}

/// `POST /agent/snapshots`.
pub async fn serve(State(state): State<AppState>, headers: HeaderMap, body: Body) -> Response {
    let declared = headers
        .get(header::CONTENT_LENGTH)
        .and_then(|v| v.to_str().ok()?.parse::<usize>().ok());
    if declared.is_some_and(|n| n > MAX_SNAPSHOT_BYTES) {
        return StatusCode::PAYLOAD_TOO_LARGE.into_response();
    }
    let Some(value) = bearer(&headers) else {
        return StatusCode::UNAUTHORIZED.into_response();
    };
    let token = match agents::find(state.store.read(), value).await {
        Ok(Some(token)) => token,
        Ok(None) => return StatusCode::UNAUTHORIZED.into_response(),
        Err(err) => {
            tracing::error!(error = report(&err), "snapshot token check failed");
            return StatusCode::INTERNAL_SERVER_ERROR.into_response();
        }
    };
    let body = match read(&headers, body).await {
        Ok(body) => body,
        Err(status) => return status.into_response(),
    };
    let snapshot = Snapshot::parse(&body);

    let queue = &state.ingest;
    let mut sender = token.id.to_string();
    if token.fleet {
        sender.push(':');
        if let Ok(snapshot) = &snapshot {
            sender.push_str(&snapshot.machine_id);
        }
    }
    // A sender key holds a machine id from the body, so a fleet token's
    // senders are also held to the token's ceiling: only requests under it
    // may add a key.
    let sender = format!("sender:{sender}");
    let fleet = format!("fleet:{}", token.id);
    let allowed = if token.fleet {
        queue
            .limits
            .allow(&[(&fleet, FLEET_CEILING), (&sender, PER_SENDER)])
    } else {
        queue.limits.allow(&[(&sender, PER_SENDER)])
    };
    if !allowed {
        return too_many(WINDOW);
    }

    let snapshot = match snapshot {
        Ok(snapshot) => snapshot,
        Err(err) => {
            let status = match err {
                Unreadable::NotJson => StatusCode::BAD_REQUEST,
                Unreadable::NotSnapshot(_) => StatusCode::UNPROCESSABLE_ENTITY,
            };
            return json_line(
                status,
                &Problems {
                    errors: vec![err.message()],
                },
            );
        }
    };
    let mut problems = snapshot.problems();
    if problems.is_empty() {
        match check(&state.store, &snapshot, &token).await {
            Ok(found) => problems = found,
            Err(err) => {
                tracing::error!(error = report(&err), "snapshot check failed");
                return StatusCode::INTERNAL_SERVER_ERROR.into_response();
            }
        }
    }
    if !problems.is_empty() {
        return json_line(
            StatusCode::UNPROCESSABLE_ENTITY,
            &Problems { errors: problems },
        );
    }

    if !queue.push(Job {
        snapshot,
        token_id: token.id,
    }) {
        tracing::warn!("snapshot queue full");
        return too_many(QUEUE_RETRY_AFTER);
    }
    StatusCode::ACCEPTED.into_response()
}

/// The body, gunzipped when it says it is gzipped, at most
/// [`MAX_SNAPSHOT_BYTES`] either way. A body that doesn't gunzip reads as
/// empty, which is then refused as not JSON.
async fn read(headers: &HeaderMap, body: Body) -> Result<Bytes, StatusCode> {
    let bytes = to_bytes(body, MAX_SNAPSHOT_BYTES)
        .await
        .map_err(|_| StatusCode::PAYLOAD_TOO_LARGE)?;
    let gzipped = headers
        .get(header::CONTENT_ENCODING)
        .and_then(|v| v.to_str().ok())
        .is_some_and(|v| v.trim().eq_ignore_ascii_case("gzip"));
    if !gzipped {
        return Ok(bytes);
    }
    tokio::task::spawn_blocking(move || {
        let limit = u64::try_from(MAX_SNAPSHOT_BYTES).unwrap_or(u64::MAX) + 1;
        let mut out = Vec::new();
        if GzDecoder::new(&bytes[..])
            .take(limit)
            .read_to_end(&mut out)
            .is_err()
        {
            return Ok(Bytes::new());
        }
        if out.len() > MAX_SNAPSHOT_BYTES {
            return Err(StatusCode::PAYLOAD_TOO_LARGE);
        }
        Ok(Bytes::from(out))
    })
    .await
    .map_err(|_| StatusCode::INTERNAL_SERVER_ERROR)?
}

fn too_many(wait: Duration) -> Response {
    let mut response = StatusCode::TOO_MANY_REQUESTS.into_response();
    response
        .headers_mut()
        .insert(header::RETRY_AFTER, HeaderValue::from(wait.as_secs()));
    response
}
