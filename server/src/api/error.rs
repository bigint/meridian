//! Every error body carries a sentence for people: `error`, or `message` (the web's `messageOf` reads both).

use std::error::Error as StdError;
use std::time::Duration;

use axum::Json;
use axum::extract::Request;
use axum::http::{HeaderValue, StatusCode, header};
use axum::middleware::Next;
use axum::response::{IntoResponse, Response};
use meridian_proto::runtime::report;
use serde_json::json;

use crate::form::FieldErrors;
use crate::store::LOCK_NOT_AVAILABLE;

pub const REQUEST_ID: &str = "x-request-id";

pub const MSG_UNREADABLE: &str = "That request couldn't be read.";
pub const MSG_NOT_SIGNED_IN: &str = "Not signed in.";
pub const MSG_NOT_FOUND: &str = "Not found.";
pub const MSG_SOMETHING_WRONG: &str = "Something went wrong.";
pub const MSG_BUSY: &str = "Meridian is busy; try again in a moment.";
pub const MSG_WRONG_METHOD: &str = "That method isn't allowed here.";
const BUSY_RETRY_AFTER: Duration = Duration::from_secs(5);

#[derive(Debug)]
pub enum ApiError {
    Unreadable,
    NotSignedIn,
    Forbidden,
    NotFound,
    Invalid(FieldErrors),
    Message {
        status: StatusCode,
        message: String,
        retry_after: Option<Duration>,
    },
    /// The cause is logged with the request, never sent.
    Internal(Box<dyn StdError + Send + Sync>),
}

impl ApiError {
    /// The one answer for a record that isn't there; [`ApiError::NotFound`] is for a path no route takes.
    pub fn not_found(kind: &str) -> Self {
        Self::message(StatusCode::NOT_FOUND, format!("No such {kind}."))
    }

    pub fn invalid(errors: FieldErrors) -> Self {
        Self::Invalid(errors)
    }

    pub fn message(status: StatusCode, message: impl Into<String>) -> Self {
        Self::Message {
            status,
            message: message.into(),
            retry_after: None,
        }
    }

    pub fn busy() -> Self {
        Self::Message {
            status: StatusCode::TOO_MANY_REQUESTS,
            message: MSG_BUSY.to_owned(),
            retry_after: Some(BUSY_RETRY_AFTER),
        }
    }

    pub fn unavailable(message: impl Into<String>) -> Self {
        Self::message(StatusCode::SERVICE_UNAVAILABLE, message)
    }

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
    /// A write that waited too long for the write lock is 503, to retry.
    fn from(err: sqlx::Error) -> Self {
        match &err {
            sqlx::Error::Database(db) if db.code().as_deref() == Some(LOCK_NOT_AVAILABLE) => {
                tracing::warn!(error = report(&err), "waited too long for the write lock");
                Self::Message {
                    status: StatusCode::SERVICE_UNAVAILABLE,
                    message: MSG_BUSY.to_owned(),
                    retry_after: Some(BUSY_RETRY_AFTER),
                }
            }
            _ => Self::internal(err),
        }
    }
}

#[derive(Clone, Debug)]
pub struct Failure(pub String);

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
