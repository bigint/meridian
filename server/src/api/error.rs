//! The API's failures, as the frontend expects them: a status and a JSON body
//! of `{"error": "<sentence>"}`, or `{"errors": {"<field>": [...]}}` for a
//! form with problems. A handler returns `Result<_, ApiError>`; anything
//! unexpected becomes a 500 whose cause is logged, never shown.

use std::error::Error as StdError;
use std::time::Duration;

use axum::Json;
use axum::extract::Request;
use axum::http::{HeaderValue, StatusCode, header};
use axum::middleware::Next;
use axum::response::{IntoResponse, Response};
use serde_json::json;

use crate::form::FieldErrors;
use crate::report::report;

/// The header a request id arrives in, set by the request log.
pub const REQUEST_ID: &str = "x-request-id";

/// The body of a request that can't be read: bad JSON, a missing body, a
/// path or query parameter of the wrong type.
pub const MSG_UNREADABLE: &str = "That request couldn't be read.";
pub const MSG_NOT_SIGNED_IN: &str = "Not signed in.";
pub const MSG_NOT_FOUND: &str = "Not found.";
pub const MSG_SOMETHING_WRONG: &str = "Something went wrong.";
pub const MSG_TRY_LATER: &str = "Try again later.";

/// A failed request. Build one with the constructors below.
#[derive(Debug)]
pub enum ApiError {
    /// 400: the request can't be read.
    Unreadable,
    /// 401: no session.
    NotSignedIn,
    /// 403, as plain text: the host, scheme or origin isn't allowed.
    Forbidden,
    /// 404 `{"error": "Not found."}`.
    NotFound,
    /// 422 `{"errors": {...}}`.
    Invalid(FieldErrors),
    /// A status with `{"error": message}`, and a `Retry-After` when given.
    Message {
        status: StatusCode,
        message: String,
        retry_after: Option<Duration>,
    },
    /// A status with no body.
    Empty(StatusCode),
    /// 500: something failed that the client can't fix. The cause is logged
    /// with the request, never sent.
    Internal(Box<dyn StdError + Send + Sync>),
}

impl ApiError {
    /// 400 `{"error": "That request couldn't be read."}`.
    pub fn unreadable() -> Self {
        Self::Unreadable
    }

    /// 401 `{"error": "Not signed in."}`.
    pub fn not_signed_in() -> Self {
        Self::NotSignedIn
    }

    /// 403 `Forbidden`, as plain text.
    pub fn forbidden() -> Self {
        Self::Forbidden
    }

    /// 404 `{"error": "Not found."}`.
    pub fn not_found() -> Self {
        Self::NotFound
    }

    /// 422 `{"errors": {...}}`.
    pub fn invalid(errors: FieldErrors) -> Self {
        Self::Invalid(errors)
    }

    /// `status` with `{"error": message}`, such as 404 "No such service." or
    /// 409 for a conflict.
    pub fn message(status: StatusCode, message: impl Into<String>) -> Self {
        Self::Message {
            status,
            message: message.into(),
            retry_after: None,
        }
    }

    /// 429 `{"error": message}` with `Retry-After` in whole seconds.
    pub fn too_many(message: impl Into<String>, retry_after: Duration) -> Self {
        Self::Message {
            status: StatusCode::TOO_MANY_REQUESTS,
            message: message.into(),
            retry_after: Some(retry_after),
        }
    }

    /// `status` with an empty body, such as `GET /api/session` signed out.
    pub fn empty(status: StatusCode) -> Self {
        Self::Empty(status)
    }

    /// 500 `{"error": "Something went wrong."}`, logging `err`.
    pub fn internal(err: impl Into<Box<dyn StdError + Send + Sync>>) -> Self {
        Self::Internal(err.into())
    }
}

impl From<FieldErrors> for ApiError {
    fn from(errors: FieldErrors) -> Self {
        Self::Invalid(errors)
    }
}

impl From<sqlx::Error> for ApiError {
    fn from(err: sqlx::Error) -> Self {
        Self::internal(err)
    }
}

/// The cause of a 500, carried from the handler to [`log_failures`] in the
/// response's extensions.
#[derive(Clone, Debug)]
pub struct Failure(pub String);

/// `{"error": message}` with `status`.
pub fn error_body(status: StatusCode, message: &str) -> Response {
    (status, Json(json!({ "error": message }))).into_response()
}

impl IntoResponse for ApiError {
    fn into_response(self) -> Response {
        match self {
            Self::Unreadable => error_body(StatusCode::BAD_REQUEST, MSG_UNREADABLE),
            Self::NotSignedIn => error_body(StatusCode::UNAUTHORIZED, MSG_NOT_SIGNED_IN),
            Self::Forbidden => (
                StatusCode::FORBIDDEN,
                [(header::CONTENT_TYPE, "text/plain; charset=utf-8")],
                "Forbidden\n",
            )
                .into_response(),
            Self::NotFound => error_body(StatusCode::NOT_FOUND, MSG_NOT_FOUND),
            Self::Invalid(errors) => (
                StatusCode::UNPROCESSABLE_ENTITY,
                Json(json!({ "errors": errors })),
            )
                .into_response(),
            Self::Message {
                status,
                message,
                retry_after,
            } => {
                let mut response = error_body(status, &message);
                if let Some(wait) = retry_after {
                    response
                        .headers_mut()
                        .insert(header::RETRY_AFTER, HeaderValue::from(wait.as_secs()));
                }
                response
            }
            Self::Empty(status) => status.into_response(),
            Self::Internal(err) => {
                let mut response =
                    error_body(StatusCode::INTERNAL_SERVER_ERROR, MSG_SOMETHING_WRONG);
                response
                    .extensions_mut()
                    .insert(Failure(report(err.as_ref())));
                response
            }
        }
    }
}

/// Logs the cause of each 500 a handler returned, with the request it
/// failed: the line operators look for when a page says something went
/// wrong.
pub async fn log_failures(request: Request, next: Next) -> Response {
    let method = request.method().clone();
    let path = request.uri().path().to_owned();
    let request_id = request
        .headers()
        .get(REQUEST_ID)
        .and_then(|v| v.to_str().ok())
        .unwrap_or_default()
        .to_owned();
    let mut response = next.run(request).await;
    if let Some(Failure(error)) = response.extensions_mut().remove::<Failure>() {
        tracing::error!(%request_id, %method, %path, %error, "request failed");
    }
    response
}
