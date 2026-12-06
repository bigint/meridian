//! `POST /agent/snapshots`: authenticate, read, check, queue, and answer
//! fast. The queue's task does the writing.
//!
//! Answers: 202, 401 or 413 with no body; 400 (not JSON) or 422 (not a
//! snapshot, or one refused) with `{"errors": ["…"]}`; 429 with
//! `Retry-After` when the queue is full.

use axum::body::{Body, to_bytes};
use axum::extract::State;
use axum::http::{HeaderMap, StatusCode, header};
use axum::response::{IntoResponse, Response};
use meridian_proto::agent::snapshot::MAX_SNAPSHOT_BYTES;
use meridian_proto::runtime::report;
use serde::Serialize;

use super::snapshot::{Snapshot, Unreadable};
use super::{Job, check};
use crate::agents;
use crate::api::AppState;
use crate::join::{bearer, json_line};

/// What a full queue tells the agent to wait, in seconds.
const QUEUE_RETRY_AFTER: u64 = 15;

#[derive(Serialize)]
struct Problems {
    errors: Vec<String>,
}

/// `POST /agent/snapshots`.
pub async fn serve(State(state): State<AppState>, headers: HeaderMap, body: Body) -> Response {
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
    let Ok(body) = to_bytes(body, MAX_SNAPSHOT_BYTES).await else {
        return StatusCode::PAYLOAD_TOO_LARGE.into_response();
    };
    let snapshot = match Snapshot::parse(&body) {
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

    if !state.ingest.push(Job {
        snapshot,
        token_id: token.id,
    }) {
        tracing::warn!("snapshot queue full");
        return (
            StatusCode::TOO_MANY_REQUESTS,
            [(header::RETRY_AFTER, QUEUE_RETRY_AFTER)],
        )
            .into_response();
    }
    StatusCode::ACCEPTED.into_response()
}
