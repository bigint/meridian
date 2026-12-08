use axum::body::{Body, to_bytes};
use axum::extract::State;
use axum::http::{HeaderMap, StatusCode, header};
use axum::response::{IntoResponse, Response};
use meridian_proto::node::JoinRequest;
use meridian_proto::runtime::report;
use serde::Serialize;

use super::{JoinError, Peer, join};
use crate::api::AppState;
use crate::live::Topic;

const MAX_BODY: usize = 16 << 10;

pub async fn serve(
    State(state): State<AppState>,
    Peer(peer): Peer,
    headers: HeaderMap,
    body: Body,
) -> Response {
    let Some(request) = read(body).await else {
        return answer(
            StatusCode::BAD_REQUEST,
            &Error {
                error: "The join request couldn't be read.",
            },
        );
    };
    let seen = super::client_ip(&headers, peer);
    match join(&state.store, &request, seen, crate::store::now()).await {
        Ok(joined) => {
            state.live.publish([Topic::Fleet]);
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

pub fn answer<T: Serialize>(status: StatusCode, value: &T) -> Response {
    match serde_json::to_vec(value) {
        Ok(body) => (status, [(header::CONTENT_TYPE, "application/json")], body).into_response(),
        Err(err) => {
            tracing::error!(error = %err, "join: encode the answer");
            StatusCode::INTERNAL_SERVER_ERROR.into_response()
        }
    }
}
