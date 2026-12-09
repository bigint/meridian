//! Fails closed: an `/api/` request without a session gets 401 before routing unless its method and path are public.

use axum::extract::{Request, State};
use axum::http::{HeaderMap, Method, header};
use axum::middleware::Next;
use axum::response::{IntoResponse, Response};
use meridian_proto::runtime::report;

use super::error::{ApiError, REQUEST_ID};
use super::extract::SignedIn;
use super::state::AppState;
use crate::auth::COOKIE;

const PUBLIC: [(Method, &str); 5] = [
    (Method::GET, "/api/session"),
    (Method::POST, "/api/session"),
    (Method::DELETE, "/api/session"),
    (Method::GET, "/api/setup"),
    (Method::POST, "/api/setup"),
];

fn is_public(method: &Method, path: &str) -> bool {
    PUBLIC.iter().any(|(m, p)| m == method && *p == path)
}

/// From the first `Cookie` header that has one.
pub fn session_token(headers: &HeaderMap) -> Option<&str> {
    cookie(headers, COOKIE)
}

/// The first cookie called `name`.
pub fn cookie<'h>(headers: &'h HeaderMap, name: &str) -> Option<&'h str> {
    headers
        .get_all(header::COOKIE)
        .iter()
        .filter_map(|v| v.to_str().ok())
        .flat_map(|v| v.split(';'))
        .filter_map(|pair| pair.trim().split_once('='))
        .find(|(n, _)| *n == name)
        .map(|(_, value)| value.trim_matches('"'))
}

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
