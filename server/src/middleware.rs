//! `/up` and agent endpoints skip the host check: they send no cookie, so DNS rebinding can't hurt them.

use std::sync::Arc;
use std::time::Instant;

use axum::Router;
use axum::extract::{Request, State};
use axum::http::{HeaderMap, HeaderName, HeaderValue, Method, Uri, header};
use axum::middleware::{Next, from_fn, from_fn_with_state};
use axum::response::{IntoResponse, Response};

use crate::api::AppState;
use crate::api::error::{ApiError, REQUEST_ID};

const HSTS: HeaderValue = HeaderValue::from_static("max-age=63072000; includeSubDomains");
const NOSNIFF: HeaderValue = HeaderValue::from_static("nosniff");
const X_CONTENT_TYPE_OPTIONS: HeaderName = HeaderName::from_static("x-content-type-options");
const MAX_REQUEST_ID: usize = 255;

pub fn layer(router: Router, state: &AppState) -> Router {
    let site = Arc::new(Site::new(&state.config.url, state.config.https));
    // Each layer wraps everything added before it: the last runs first.
    router
        .layer(from_fn_with_state(Arc::clone(&site), require_origin))
        .layer(from_fn_with_state(Arc::clone(&site), hsts))
        .layer(from_fn_with_state(site, check_host))
        .layer(from_fn(no_sniff))
        .layer(from_fn(log_requests))
}

#[derive(Debug)]
struct Site {
    host: String,
    origin: String,
    https: bool,
}

impl Site {
    fn new(url: &url::Url, https: bool) -> Self {
        let host = url.host_str().unwrap_or_default();
        Self {
            host: host
                .trim_start_matches('[')
                .trim_end_matches(']')
                .to_owned(),
            origin: url.origin().ascii_serialization(),
            https,
        }
    }
}

// Never logs a query string, header, cookie or body.
async fn log_requests(mut request: Request, next: Next) -> Response {
    let start = Instant::now();
    let id = request
        .headers()
        .get(REQUEST_ID)
        .filter(|v| well_formed_id(v.as_bytes()))
        .cloned()
        .unwrap_or_else(new_request_id);
    request.headers_mut().insert(REQUEST_ID, id.clone());
    let quiet = is_health_check(request.method(), request.uri());
    let method = request.method().clone();
    let path = request.uri().path().to_owned();

    let mut response = next.run(request).await;
    if !quiet {
        tracing::info!(
            request_id = id.to_str().unwrap_or_default(),
            %method,
            path,
            status = response.status().as_u16(),
            duration = ?start.elapsed(),
            "request"
        );
    }
    response.headers_mut().insert(REQUEST_ID, id);
    response
}

fn well_formed_id(id: &[u8]) -> bool {
    (1..=MAX_REQUEST_ID).contains(&id.len())
        && id.iter().all(|b| b.is_ascii_alphanumeric() || *b == b'-')
}

fn new_request_id() -> HeaderValue {
    let mut bytes = [0u8; 16];
    rand::fill(&mut bytes);
    // Hex digits are always a valid header value.
    HeaderValue::from_str(&hex::encode(bytes)).unwrap_or(HeaderValue::from_static("-"))
}

async fn no_sniff(request: Request, next: Next) -> Response {
    let mut response = next.run(request).await;
    response
        .headers_mut()
        .insert(X_CONTENT_TYPE_OPTIONS, NOSNIFF);
    response
}

async fn check_host(State(site): State<Arc<Site>>, request: Request, next: Next) -> Response {
    let allowed = is_health_check(request.method(), request.uri())
        || is_agent(request.method(), request.uri().path())
        || host_name(request_host(&request)).eq_ignore_ascii_case(&site.host);
    if !allowed {
        return ApiError::forbidden().into_response();
    }
    next.run(request).await
}

async fn hsts(State(site): State<Arc<Site>>, request: Request, next: Next) -> Response {
    let health = is_health_check(request.method(), request.uri());
    let mut response = next.run(request).await;
    if site.https && !health {
        response
            .headers_mut()
            .insert(header::STRICT_TRANSPORT_SECURITY, HSTS);
    }
    response
}

async fn require_origin(State(site): State<Arc<Site>>, request: Request, next: Next) -> Response {
    let safe = matches!(
        *request.method(),
        Method::GET | Method::HEAD | Method::OPTIONS
    );
    if !safe && request.uri().path().starts_with("/api/") {
        let same_origin = request
            .headers()
            .get(header::ORIGIN)
            .is_some_and(|o| o.as_bytes().eq_ignore_ascii_case(site.origin.as_bytes()));
        if !same_origin {
            return ApiError::forbidden().into_response();
        }
    }
    next.run(request).await
}

fn is_health_check(method: &Method, uri: &Uri) -> bool {
    uri.path() == "/up" && matches!(*method, Method::GET | Method::HEAD)
}

fn is_agent(method: &Method, path: &str) -> bool {
    if path.starts_with("/agent/builds/") {
        return matches!(*method, Method::POST | Method::GET);
    }
    // Another replica, at the address it dials, fetching a moved volume this one keeps.
    if path.starts_with("/agent/peer/volumes/") {
        return *method == Method::GET;
    }
    // A node sending or taking a moved volume.
    if path.starts_with("/agent/volumes/") {
        return matches!(*method, Method::PUT | Method::GET | Method::POST);
    }
    match *method {
        Method::POST => matches!(
            path,
            "/agent/snapshots" | "/agent/telemetry" | "/agent/reports" | "/agent/join"
        ),
        Method::GET => matches!(path, "/agent/control" | "/agent/node" | "/agent/peer"),
        Method::PUT => path == "/agent/node",
        _ => false,
    }
}

fn request_host(request: &Request) -> &str {
    request
        .uri()
        .authority()
        .map(axum::http::uri::Authority::as_str)
        .or_else(|| header_str(request.headers(), &header::HOST))
        .unwrap_or_default()
}

fn header_str<'a>(headers: &'a HeaderMap, name: &HeaderName) -> Option<&'a str> {
    headers.get(name).and_then(|v| v.to_str().ok())
}

fn host_name(host: &str) -> &str {
    if let Some(rest) = host.strip_prefix('[') {
        return rest.split_once(']').map_or(rest, |(addr, _)| addr);
    }
    match host.split_once(':') {
        // More than one colon is a bare IPv6 address, with no port.
        Some((name, port)) if !port.contains(':') => name,
        _ => host,
    }
}
