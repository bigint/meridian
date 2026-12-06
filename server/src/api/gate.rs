//! The API's gate, which fails closed. For every path under `/api/` it
//! resumes the session the `meridian_session` cookie names and puts
//! [`SignedIn`] in the request; a request without a session gets 401 "Not
//! signed in." before routing, whether or not a route serves its path,
//! unless its method and path are public. Everything else (`/up`, `/live`,
//! `/agent/*` and the web pages) passes untouched: those check their own
//! credentials.

use axum::extract::{Request, State};
use axum::http::{HeaderMap, Method, header};
use axum::middleware::Next;
use axum::response::{IntoResponse, Response};
use meridian_proto::runtime::report;

use super::error::{ApiError, REQUEST_ID};
use super::extract::SignedIn;
use super::state::AppState;
use crate::auth::COOKIE;

/// The routes under `/api` that answer signed out: reading, starting and
/// ending a session, and first run.
const PUBLIC: [(Method, &str); 5] = [
    (Method::GET, "/api/session"),
    (Method::POST, "/api/session"),
    (Method::DELETE, "/api/session"),
    (Method::GET, "/api/setup"),
    (Method::POST, "/api/setup"),
];

pub(super) fn is_public(method: &Method, path: &str) -> bool {
    PUBLIC.iter().any(|(m, p)| m == method && *p == path)
}

/// The session cookie's value, from the first `Cookie` header that has one.
pub fn session_token(headers: &HeaderMap) -> Option<&str> {
    headers
        .get_all(header::COOKIE)
        .iter()
        .filter_map(|v| v.to_str().ok())
        .flat_map(|v| v.split(';'))
        .filter_map(|pair| pair.trim().split_once('='))
        .find(|(name, _)| *name == COOKIE)
        .map(|(_, value)| value.trim_matches('"'))
}

/// The gate, as middleware.
pub async fn authenticate(
    State(state): State<AppState>,
    mut request: Request,
    next: Next,
) -> Response {
    let path = request.uri().path();
    if !path.starts_with("/api/") {
        return next.run(request).await;
    }
    let resumed = match session_token(request.headers()) {
        Some(token) => state.auth.resume_session(token).await,
        None => Ok(None),
    };
    match resumed {
        Ok(Some((session, user))) => {
            request.extensions_mut().insert(SignedIn { user, session });
        }
        Ok(None) if is_public(request.method(), path) => {}
        Ok(None) => return ApiError::not_signed_in().into_response(),
        Err(err) => {
            let request_id = request
                .headers()
                .get(REQUEST_ID)
                .and_then(|v| v.to_str().ok())
                .unwrap_or_default();
            tracing::error!(
                request_id,
                method = %request.method(),
                path,
                error = report(&err),
                "resume session failed"
            );
            return ApiError::internal(err).into_response();
        }
    }
    next.run(request).await
}
