//! `POST /agent/join`, which `install.sh` calls with the join token from the
//! line Meridian showed. Answers as JSON: 200 with the server's place, 400
//! for a body that can't be read or a tailnet name or Tailscale node ID
//! that doesn't parse, 410 for a used or expired token, and 409 for a
//! machine already joined from another Tailscale node or still reporting,
//! or no node index left.

use axum::body::{Body, to_bytes};
use axum::extract::State;
use axum::http::{StatusCode, header};
use axum::response::{IntoResponse, Response};
use meridian_proto::node::JoinRequest;
use meridian_proto::runtime::report;
use serde::Serialize;

use super::{JoinError, join};
use crate::api::AppState;

/// The most of a join body that is read.
const MAX_BODY: usize = 16 << 10;

/// `POST /agent/join`.
pub async fn serve(State(state): State<AppState>, body: Body) -> Response {
    let Some(request) = read(body).await else {
        return answer(
            StatusCode::BAD_REQUEST,
            &Error {
                error: "The join request couldn't be read.",
            },
        );
    };
    match join(&state.store, &request, crate::store::now()).await {
        Ok(joined) => {
            state.live.changed();
            answer(StatusCode::OK, &joined)
        }
        Err(err @ JoinError::Invalid(_)) => refuse(StatusCode::BAD_REQUEST, &err),
        Err(err @ JoinError::Gone) => refuse(StatusCode::GONE, &err),
        Err(err @ (JoinError::Full | JoinError::Taken | JoinError::Reporting)) => {
            refuse(StatusCode::CONFLICT, &err)
        }
        Err(err) => {
            tracing::error!(error = report(&err), "join failed");
            answer(
                StatusCode::INTERNAL_SERVER_ERROR,
                &Error {
                    error: "Something went wrong.",
                },
            )
        }
    }
}

/// The body as a join request, when it is one that names a token.
async fn read(body: Body) -> Option<JoinRequest> {
    let bytes = to_bytes(body, MAX_BODY).await.ok()?;
    serde_json::from_slice::<JoinRequest>(&bytes)
        .ok()
        .filter(|request| !request.token.is_empty())
}

#[derive(Serialize)]
struct Error<'a> {
    error: &'a str,
}

fn refuse(status: StatusCode, err: &JoinError) -> Response {
    answer(
        status,
        &Error {
            error: &err.to_string(),
        },
    )
}

/// `value` as JSON: how the agents' endpoints answer.
pub fn answer<T: Serialize>(status: StatusCode, value: &T) -> Response {
    match serde_json::to_vec(value) {
        Ok(body) => (status, [(header::CONTENT_TYPE, "application/json")], body).into_response(),
        Err(err) => {
            tracing::error!(error = %err, "join: encode the answer");
            StatusCode::INTERNAL_SERVER_ERROR.into_response()
        }
    }
}
