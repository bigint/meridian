//! In development, the reverse proxy to the web app's dev server (Vite): every
//! request Meridian doesn't serve itself. Bodies stream both ways, and
//! WebSocket upgrades (Vite's hot reload) are joined end to end. The proxy
//! doesn't compress: `Accept-Encoding` passes through to the dev server.

use std::net::SocketAddr;
use std::time::Duration;

use axum::body::Body;
use axum::extract::{ConnectInfo, Request};
use axum::http::header::{
    CONNECTION, CONTENT_TYPE, COOKIE, FORWARDED, HOST, HeaderMap, HeaderName, HeaderValue,
    PROXY_AUTHENTICATE, PROXY_AUTHORIZATION, RETRY_AFTER, TE, TRAILER, TRANSFER_ENCODING, UPGRADE,
};
use axum::http::uri::PathAndQuery;
use axum::http::{Extensions, StatusCode, Uri, Version};
use axum::response::{IntoResponse, Response};
use hyper::upgrade::OnUpgrade;
use hyper_util::client::legacy::Client;
use hyper_util::client::legacy::connect::HttpConnector;
use hyper_util::rt::{TokioExecutor, TokioIo, TokioTimer};
use meridian_proto::runtime::report;

use crate::middleware::request_host;

/// What the proxy answers while the dev server can't be reached.
const STARTING_BODY: &str = "Meridian is starting. Try again in a moment.";
/// What it answers when the dev server takes too long to start its response.
const SLOW_BODY: &str = "Meridian's web server took too long to answer. Try again.";
/// How long the proxy waits for the dev server's response headers. A server
/// that accepts a request and never answers would otherwise hold the
/// browser's request open for as long as the browser waits.
const RESPONSE_HEADER_TIMEOUT: Duration = Duration::from_secs(60);

const X_FORWARDED_FOR: HeaderName = HeaderName::from_static("x-forwarded-for");
const X_FORWARDED_HOST: HeaderName = HeaderName::from_static("x-forwarded-host");
const X_FORWARDED_PROTO: HeaderName = HeaderName::from_static("x-forwarded-proto");

/// The headers that describe one connection rather than the message, which
/// a proxy must not pass on.
const HOP_BY_HOP: [HeaderName; 9] = [
    CONNECTION,
    HeaderName::from_static("proxy-connection"),
    HeaderName::from_static("keep-alive"),
    PROXY_AUTHENTICATE,
    PROXY_AUTHORIZATION,
    TE,
    TRAILER,
    TRANSFER_ENCODING,
    UPGRADE,
];

/// Where the web app's dev server listens, as `web/package.json`'s `dev`
/// script starts it.
const DEV_ADDR: &str = "127.0.0.1:3001";

/// The dev server at [`DEV_ADDR`], with a pooled HTTP/1.1 client to it.
/// Cloning it is cheap: clones share the connections.
#[derive(Clone, Debug)]
pub struct DevProxy {
    client: Client<HttpConnector, Body>,
}

impl DevProxy {
    pub fn new() -> Self {
        let mut connector = HttpConnector::new();
        connector.set_connect_timeout(Some(Duration::from_secs(10)));
        connector.set_nodelay(true);
        let client = Client::builder(TokioExecutor::new())
            .pool_timer(TokioTimer::new())
            .pool_idle_timeout(Duration::from_secs(90))
            .build(connector);
        Self { client }
    }

    /// Hands the request to the dev server. While it can't be reached,
    /// answers 502 "starting"; when it takes more than a minute to answer,
    /// 504. `public_https` is whether Meridian is reached over HTTPS.
    pub async fn forward(&self, mut request: Request, public_https: bool) -> Response {
        let method = request.method().clone();
        let path = request.uri().path().to_owned();
        let upgrade = upgrade_protocol(&request);
        let client_upgrade = upgrade.is_some().then(|| hyper::upgrade::on(&mut request));
        let outgoing = match outgoing(request, public_https, upgrade) {
            Ok(outgoing) => outgoing,
            Err(err) => {
                tracing::warn!(%method, path, error = report(&err), "web server request failed");
                return starting();
            }
        };
        let response = match tokio::time::timeout(
            RESPONSE_HEADER_TIMEOUT,
            self.client.request(outgoing),
        )
        .await
        {
            Ok(Ok(response)) => response,
            Ok(Err(err)) => {
                // The path only: a query string may carry anything.
                tracing::warn!(%method, path, error = report(&err), "web server request failed");
                return starting();
            }
            Err(_) => {
                tracing::warn!(%method, path, "web server request failed: no answer in time");
                return too_slow();
            }
        };
        match client_upgrade {
            Some(client) if response.status() == StatusCode::SWITCHING_PROTOCOLS => {
                join_upgrade(response, client)
            }
            _ => {
                let (mut parts, body) = response.into_parts();
                remove_hop_by_hop(&mut parts.headers);
                Response::from_parts(parts, Body::new(body))
            }
        }
    }
}

/// The request to send to the dev server: the same method, path, body and `Host`,
/// the hop-by-hop headers dropped and the forwarding headers set.
fn outgoing(
    request: Request,
    public_https: bool,
    upgrade: Option<HeaderValue>,
) -> Result<Request, axum::http::Error> {
    let host = request_host(&request).to_owned();
    let peer = request
        .extensions()
        .get::<ConnectInfo<SocketAddr>>()
        .map(|ConnectInfo(addr)| addr.ip().to_canonical().to_string());
    let (mut parts, body) = request.into_parts();
    let path = parts.uri.path_and_query().map_or("/", PathAndQuery::as_str);
    parts.uri = Uri::builder()
        .scheme("http")
        .authority(DEV_ADDR)
        .path_and_query(path)
        .build()?;
    let from_h2 = parts.version == Version::HTTP_2;
    parts.version = Version::HTTP_11;
    parts.extensions = Extensions::new();

    let headers = &mut parts.headers;
    let trailers = list_has(headers, &TE, "trailers");
    remove_hop_by_hop(headers);
    if trailers {
        headers.insert(TE, HeaderValue::from_static("trailers"));
    }
    if let Some(protocol) = upgrade {
        headers.insert(CONNECTION, HeaderValue::from_static("upgrade"));
        headers.insert(UPGRADE, protocol);
    }
    if from_h2 {
        // HTTP/2 has no Host header and may split Cookie; HTTP/1.1 wants
        // one of each.
        join_cookies(headers);
    }
    if let Ok(value) = HeaderValue::from_str(&host) {
        headers.insert(HOST, value);
    }

    // What a proxy in front (Tailscale Serve) already put in X-Forwarded-For stays,
    // with this connection's address after it. Its scheme stands too.
    let prior_for = joined(headers, &X_FORWARDED_FOR);
    let proto = match headers.get(X_FORWARDED_PROTO) {
        Some(proto) if !proto.is_empty() => proto.clone(),
        _ if public_https => HeaderValue::from_static("https"),
        _ => HeaderValue::from_static("http"),
    };
    headers.remove(FORWARDED);
    headers.remove(X_FORWARDED_FOR);
    headers.remove(X_FORWARDED_HOST);
    let forwarded_for = match (prior_for, peer) {
        (Some(prior), Some(peer)) => Some(format!("{prior}, {peer}")),
        (prior, peer) => prior.or(peer),
    };
    if let Some(value) = forwarded_for.and_then(|v| HeaderValue::from_str(&v).ok()) {
        headers.insert(X_FORWARDED_FOR, value);
    }
    if let Ok(value) = HeaderValue::from_str(&host)
        && !host.is_empty()
    {
        headers.insert(X_FORWARDED_HOST, value);
    }
    headers.insert(X_FORWARDED_PROTO, proto);

    Ok(Request::from_parts(parts, body))
}

/// Answers the browser's 101 and joins the two upgraded connections until
/// either side closes.
fn join_upgrade(mut response: Response<hyper::body::Incoming>, client: OnUpgrade) -> Response {
    let upstream = hyper::upgrade::on(&mut response);
    tokio::spawn(async move {
        match tokio::try_join!(client, upstream) {
            Ok((client, upstream)) => {
                let (mut client, mut upstream) = (TokioIo::new(client), TokioIo::new(upstream));
                let _ = tokio::io::copy_bidirectional(&mut client, &mut upstream).await;
            }
            Err(err) => tracing::debug!(error = report(&err), "web server upgrade failed"),
        }
    });
    let (parts, _) = response.into_parts();
    Response::from_parts(parts, Body::empty())
}

/// 502 with `Retry-After: 2`: the dev server isn't up yet, or not any more.
fn starting() -> Response {
    (
        StatusCode::BAD_GATEWAY,
        [(CONTENT_TYPE, "text/plain"), (RETRY_AFTER, "2")],
        STARTING_BODY,
    )
        .into_response()
}

/// 504: the dev server took the request and didn't answer.
fn too_slow() -> Response {
    (
        StatusCode::GATEWAY_TIMEOUT,
        [(CONTENT_TYPE, "text/plain")],
        SLOW_BODY,
    )
        .into_response()
}

/// The protocol an HTTP/1.1 request asks to switch to, when it asks.
fn upgrade_protocol(request: &Request) -> Option<HeaderValue> {
    if request.version() != Version::HTTP_11 || !list_has(request.headers(), &CONNECTION, "upgrade")
    {
        return None;
    }
    request.headers().get(UPGRADE).cloned()
}

/// Removes the hop-by-hop headers, including any the `Connection` header
/// names.
fn remove_hop_by_hop(headers: &mut HeaderMap) {
    let named: Vec<HeaderName> = headers
        .get_all(CONNECTION)
        .iter()
        .filter_map(|value| value.to_str().ok())
        .flat_map(|value| value.split(','))
        .filter_map(|name| HeaderName::from_bytes(name.trim().as_bytes()).ok())
        .collect();
    for name in named.into_iter().chain(HOP_BY_HOP) {
        headers.remove(name);
    }
}

/// Whether the comma-separated header `name` lists `token`.
fn list_has(headers: &HeaderMap, name: &HeaderName, token: &str) -> bool {
    headers
        .get_all(name)
        .iter()
        .filter_map(|value| value.to_str().ok())
        .flat_map(|value| value.split(','))
        .any(|item| item.trim().eq_ignore_ascii_case(token))
}

/// Every value of `name` joined with `, `; `None` when there is none.
fn joined(headers: &HeaderMap, name: &HeaderName) -> Option<String> {
    let values: Vec<&str> = headers
        .get_all(name)
        .iter()
        .filter_map(|value| value.to_str().ok())
        .collect();
    (!values.is_empty()).then(|| values.join(", "))
}

/// Joins the `Cookie` headers into one, as HTTP/1.1 wants.
fn join_cookies(headers: &mut HeaderMap) {
    if headers.get_all(COOKIE).iter().count() < 2 {
        return;
    }
    let cookies: Vec<&[u8]> = headers
        .get_all(COOKIE)
        .iter()
        .map(HeaderValue::as_bytes)
        .collect();
    if let Ok(value) = HeaderValue::from_bytes(&cookies.join(&b"; "[..])) {
        headers.insert(COOKIE, value);
    }
}
