//! `POST /agent/join`, which `install.sh` calls with the join token from the
//! line Meridian showed. Answers as JSON with a trailing newline: 200 with
//! the server's place, 400 for a body that can't be read, 410 for a used or
//! expired token, and 409 for a machine already joined with another key or
//! a mesh with no room.

use axum::body::{Body, to_bytes};
use axum::extract::State;
use axum::http::{StatusCode, header};
use axum::response::{IntoResponse, Response};
use meridian_proto::json::null_as_default;
use meridian_proto::node::JoinRequest;
use serde::{Deserialize, Serialize};

use super::{JoinError, join};
use crate::api::AppState;
use crate::report::report;

/// The most of a join body that is read.
const MAX_BODY: usize = 16 << 10;

/// A join body as read: a missing or `null` field is empty, as the token
/// check and the defaults below expect.
#[derive(Deserialize)]
struct Submitted {
    #[serde(default, deserialize_with = "null_as_default")]
    token: String,
    #[serde(default, deserialize_with = "null_as_default")]
    hostname: String,
    #[serde(default, deserialize_with = "null_as_default")]
    machine_id: String,
    #[serde(default, deserialize_with = "null_as_default")]
    public_ip: String,
    #[serde(default, deserialize_with = "null_as_default")]
    wg_public_key: String,
}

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
        Err(err @ JoinError::Gone) => refuse(StatusCode::GONE, &err),
        Err(err @ (JoinError::Full | JoinError::Taken)) => refuse(StatusCode::CONFLICT, &err),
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

/// The first JSON value of the body, when it names a token.
async fn read(body: Body) -> Option<JoinRequest> {
    let bytes = to_bytes(body, MAX_BODY).await.ok()?;
    let body: Submitted = serde_json::Deserializer::from_slice(&bytes)
        .into_iter()
        .next()?
        .ok()?;
    (!body.token.is_empty()).then_some(JoinRequest {
        token: body.token,
        hostname: body.hostname,
        machine_id: body.machine_id,
        public_ip: body.public_ip,
        wg_public_key: body.wg_public_key,
    })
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

/// `value` as JSON with a newline, as Go's encoder wrote it: the agents'
/// endpoints answer this way.
pub fn answer<T: Serialize>(status: StatusCode, value: &T) -> Response {
    match meridian_proto::json::to_vec(value) {
        Ok(mut body) => {
            body.push(b'\n');
            (status, [(header::CONTENT_TYPE, "application/json")], body).into_response()
        }
        Err(err) => {
            tracing::error!(error = %err, "join: encode the answer");
            StatusCode::INTERNAL_SERVER_ERROR.into_response()
        }
    }
}
