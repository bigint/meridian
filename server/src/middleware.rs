//! The middleware around every request, outermost first: the request log
//! (and its `X-Request-Id`), `X-Content-Type-Options: nosniff`, the host
//! check against `MERIDIAN_URL`, the HTTPS redirect and HSTS, and the Origin
//! check on changes to `/api`. The session gate (`api::gate`) runs inside
//! all of these, and the JSON extractor caps `/api` bodies at 1 MiB.
//!
//! The health check (`GET` or `HEAD /up`) passes the host and HTTPS checks
//! and writes no log line: load balancers send it with any `Host`, over
//! plain HTTP, every few seconds. The agents' endpoints pass the host check:
//! they authenticate with a token and send no cookie, which is what the
//! check guards against DNS rebinding, so they may reach Meridian under any
//! name, such as an internal one over a VPN.

use std::sync::Arc;
use std::time::Instant;

use axum::Router;
use axum::extract::{Request, State};
use axum::http::{HeaderMap, HeaderName, HeaderValue, Method, StatusCode, Uri, header};
use axum::middleware::{Next, from_fn, from_fn_with_state};
use axum::response::{IntoResponse, Response};

use crate::api::AppState;
use crate::api::error::{ApiError, REQUEST_ID};

/// What Meridian sends in `Strict-Transport-Security` over HTTPS.
const HSTS: HeaderValue = HeaderValue::from_static("max-age=63072000; includeSubDomains");
const NOSNIFF: HeaderValue = HeaderValue::from_static("nosniff");
const X_CONTENT_TYPE_OPTIONS: HeaderName = HeaderName::from_static("x-content-type-options");
const X_FORWARDED_PROTO: HeaderName = HeaderName::from_static("x-forwarded-proto");
/// The longest caller-supplied request id kept.
const MAX_REQUEST_ID: usize = 255;

/// The router wrapped in the middleware.
pub fn layer(router: Router, state: &AppState) -> Router {
    let site = Arc::new(Site::new(&state.config.url, state.config.https));
    // Each layer wraps everything added before it: the last runs first.
    router
        .layer(from_fn_with_state(Arc::clone(&site), require_origin))
        .layer(from_fn_with_state(Arc::clone(&site), require_https))
        .layer(from_fn_with_state(site, check_host))
        .layer(from_fn(no_sniff))
        .layer(from_fn(log_requests))
}

/// Where Meridian is reached, from `MERIDIAN_URL`.
#[derive(Debug)]
struct Site {
    /// The host name alone, without brackets for IPv6.
    host: String,
    /// The host and port as the URL has them, for redirects.
    authority: String,
    /// `scheme://authority`, as browsers send it in `Origin`.
    origin: String,
    https: bool,
}

impl Site {
    fn new(url: &url::Url, https: bool) -> Self {
        let host = url.host_str().unwrap_or_default();
        let authority = match url.port() {
            Some(port) => format!("{host}:{port}"),
            None => host.to_owned(),
        };
        Self {
            host: host
                .trim_start_matches('[')
                .trim_end_matches(']')
                .to_owned(),
            authority,
            origin: url.origin().ascii_serialization(),
            https,
        }
    }
}

/// Gives the request an id, kept from the caller's `X-Request-Id` when it is
/// well-formed, returned in `X-Request-Id` and passed on in the request's,
/// and writes one line per request: id, method, path, status and duration.
/// Never a query string, header, cookie or body.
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

/// 16 random bytes in hex.
fn new_request_id() -> HeaderValue {
    let mut bytes = [0u8; 16];
    rand::fill(&mut bytes);
    // Hex digits are always a valid header value.
    HeaderValue::from_str(&hex::encode(bytes)).unwrap_or(HeaderValue::from_static("-"))
}

/// Tells browsers to trust every response's `Content-Type`.
async fn no_sniff(request: Request, next: Next) -> Response {
    let mut response = next.run(request).await;
    response
        .headers_mut()
        .insert(X_CONTENT_TYPE_OPTIONS, NOSNIFF);
    response
}

/// Refuses requests for any host but `MERIDIAN_URL`'s, except the health
/// check and the agents' endpoints.
async fn check_host(State(site): State<Arc<Site>>, request: Request, next: Next) -> Response {
    let allowed = is_health_check(request.method(), request.uri())
        || is_agent(request.method(), request.uri().path())
        || host_name(request_host(&request)).eq_ignore_ascii_case(&site.host);
    if !allowed {
        return ApiError::forbidden().into_response();
    }
    next.run(request).await
}

/// When `MERIDIAN_URL` is HTTPS: redirects requests a proxy says came over
/// plain HTTP, and adds HSTS to the rest. A request with no
/// `X-Forwarded-Proto` counts as HTTPS.
async fn require_https(State(site): State<Arc<Site>>, request: Request, next: Next) -> Response {
    if !site.https || is_health_check(request.method(), request.uri()) {
        return next.run(request).await;
    }
    let over_http = request
        .headers()
        .get(X_FORWARDED_PROTO)
        .is_some_and(|v| v.as_bytes().eq_ignore_ascii_case(b"http"));
    if over_http {
        let target = format!(
            "https://{}{}",
            site.authority,
            request.uri().path_and_query().map_or("/", |p| p.as_str())
        );
        return redirect(request.method(), &target);
    }
    let mut response = next.run(request).await;
    response
        .headers_mut()
        .insert(header::STRICT_TRANSPORT_SECURITY, HSTS);
    response
}

/// Refuses changes to `/api` from any origin but `MERIDIAN_URL`'s. Every
/// change comes from a browser on this origin: the Next.js server never
/// calls the API.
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

/// 301 to `target`, with the short HTML body browsers show for a GET or
/// HEAD, as Go's `http.Redirect` writes it.
fn redirect(method: &Method, target: &str) -> Response {
    let Ok(location) = HeaderValue::from_str(target) else {
        return ApiError::unreadable().into_response();
    };
    let mut response = if matches!(*method, Method::GET | Method::HEAD) {
        let body = format!(
            "<a href=\"{}\">Moved Permanently</a>.\n\n",
            escape_html(target)
        );
        ([(header::CONTENT_TYPE, "text/html; charset=utf-8")], body).into_response()
    } else {
        ().into_response()
    };
    *response.status_mut() = StatusCode::MOVED_PERMANENTLY;
    response.headers_mut().insert(header::LOCATION, location);
    response
}

fn escape_html(text: &str) -> String {
    let mut escaped = String::with_capacity(text.len());
    for c in text.chars() {
        match c {
            '&' => escaped.push_str("&amp;"),
            '<' => escaped.push_str("&lt;"),
            '>' => escaped.push_str("&gt;"),
            '"' => escaped.push_str("&#34;"),
            '\'' => escaped.push_str("&#39;"),
            c => escaped.push(c),
        }
    }
    escaped
}

/// The health check: a `GET` or `HEAD` of `/up`. Any other method on `/up`
/// is an ordinary request, bound for the web server.
fn is_health_check(method: &Method, uri: &Uri) -> bool {
    uri.path() == "/up" && matches!(*method, Method::GET | Method::HEAD)
}

/// Whether the request is for an agent's endpoint: a snapshot, telemetry,
/// a node's report or desired state, a server joining, the live line, or a
/// builder's build jobs.
fn is_agent(method: &Method, path: &str) -> bool {
    if path.starts_with("/agent/builds/") {
        return matches!(*method, Method::POST | Method::GET);
    }
    match *method {
        Method::POST => matches!(
            path,
            "/agent/snapshots" | "/agent/telemetry" | "/agent/reports" | "/agent/join"
        ),
        Method::GET => matches!(path, "/agent/live" | "/agent/desired"),
        _ => false,
    }
}

/// The host the request is for: the URI's authority (HTTP/2, or an absolute
/// URI), else the `Host` header.
pub fn request_host(request: &Request) -> &str {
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

/// A `Host` value without its port, and an IPv6 address without brackets.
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
