//! The proxy: routes each request by host to its service's current target,
//! or on to another node's proxy, and logs it once it has finished.
//!
//! A request holds a [`Lease`] on its target until its response body has
//! been sent, or its WebSocket has closed, so a deploy or remove can drain
//! the old target before its container stops.

use std::net::SocketAddr;
use std::pin::Pin;
use std::sync::Arc;
use std::task::{Context, Poll, ready};
use std::time::{Duration, Instant};

use bytes::Bytes;
use http::header::{
    CONNECTION, CONTENT_LENGTH, CONTENT_TYPE, COOKIE, FORWARDED, HOST, HeaderMap, HeaderName,
    HeaderValue, PROXY_AUTHENTICATE, PROXY_AUTHORIZATION, TE, TRAILER, TRANSFER_ENCODING, UPGRADE,
    USER_AGENT,
};
use http::uri::PathAndQuery;
use http::{Extensions, Request, Response, StatusCode, Uri, Version};
use hyper::body::{Body, Frame, Incoming, SizeHint};
use hyper::upgrade::OnUpgrade;
use hyper_util::client::legacy::Client;
use hyper_util::client::legacy::connect::HttpConnector;
use hyper_util::rt::{TokioExecutor, TokioIo, TokioTimer};
use meridian_proto::access::{ACCESS_LEVEL, ACCESS_MSG, AccessLine};

use crate::access_log::{self, AccessLog};
use crate::remote::Remote;
use crate::report::report;
use crate::table::{Lease, Table, host_only};

/// nginx's status for a client that went away before its response was
/// sent. It is only ever logged: nobody is left to read it.
const CLIENT_CLOSED: u16 = 499;

const X_FORWARDED_FOR: HeaderName = HeaderName::from_static("x-forwarded-for");
const X_FORWARDED_HOST: HeaderName = HeaderName::from_static("x-forwarded-host");
const X_FORWARDED_PROTO: HeaderName = HeaderName::from_static("x-forwarded-proto");
const CF_CONNECTING_IP: HeaderName = HeaderName::from_static("cf-connecting-ip");
const CF_IPCOUNTRY: HeaderName = HeaderName::from_static("cf-ipcountry");
const CF_RAY: HeaderName = HeaderName::from_static("cf-ray");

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

/// The client for backends: HTTP/1.1, pooled.
pub type UpstreamClient = Client<HttpConnector, Incoming>;

pub fn upstream_client() -> UpstreamClient {
    let mut connector = HttpConnector::new();
    connector.set_connect_timeout(Some(Duration::from_secs(10)));
    connector.set_keepalive(Some(Duration::from_secs(30)));
    connector.set_nodelay(true);
    Client::builder(TokioExecutor::new())
        .pool_timer(TokioTimer::new())
        .pool_idle_timeout(Duration::from_secs(90))
        .pool_max_idle_per_host(64)
        .build(connector)
}

/// One listener's proxy.
#[derive(Debug, Clone)]
pub struct Proxy {
    table: Arc<Table>,
    /// Where hosts this node doesn't serve go: only on the tunnel listener.
    remote: Option<Arc<Remote>>,
    /// Whether the peer is a proxy the proxy trusts, a Cloudflare Tunnel
    /// connector or another node's proxy, whose forwarding headers count.
    trusted: bool,
    tls: bool,
    log: AccessLog,
    client: UpstreamClient,
}

impl Proxy {
    /// An untrusted plain-HTTP proxy with no remote routes.
    pub fn new(table: Arc<Table>, client: UpstreamClient, log: AccessLog) -> Self {
        Self {
            table,
            remote: None,
            trusted: false,
            tls: false,
            log,
            client,
        }
    }

    #[must_use]
    pub fn trusted(mut self) -> Self {
        self.trusted = true;
        self
    }

    #[must_use]
    pub fn with_remote(mut self, remote: Arc<Remote>) -> Self {
        self.remote = Some(remote);
        self
    }

    #[must_use]
    pub fn over_tls(mut self) -> Self {
        self.tls = true;
        self
    }

    /// Proxies one request from `peer`.
    pub async fn handle(
        &self,
        mut req: Request<Incoming>,
        peer: SocketAddr,
    ) -> Response<ProxyBody> {
        let start = Instant::now();
        // Two Host headers would let the backend read a host other than the
        // one routed by.
        if req.headers().get_all(HOST).iter().nth(1).is_some() {
            return bad_request();
        }
        let host = request_host(&req).to_owned();
        let Some(route) = self.route(&host) else {
            return not_found();
        };
        let line = self.access_line(&req, &host, peer, &route);
        // Logs 499 if the client goes away before the response is ready,
        // which drops this future.
        let pending = Guard(Some(Pending {
            log: self.log.clone(),
            line,
            start,
            lease: route.lease,
        }));

        let upgrade = upgrade_protocol(&req);
        let client_upgrade = upgrade.is_some().then(|| hyper::upgrade::on(&mut req));
        let outgoing = match self.outgoing(req, &route.target, &host, peer, upgrade) {
            Ok(outgoing) => outgoing,
            Err(err) => {
                tracing::warn!(target = route.target, error = %report(&err), "invalid target");
                return pending.respond_empty(StatusCode::BAD_GATEWAY);
            }
        };
        let response = match self.client.request(outgoing).await {
            Ok(response) => response,
            Err(err) => {
                tracing::warn!(
                    service = route.service,
                    target = route.target,
                    error = %report(&err),
                    "proxy error",
                );
                return pending.respond_empty(StatusCode::BAD_GATEWAY);
            }
        };
        match client_upgrade {
            Some(client) if response.status() == StatusCode::SWITCHING_PROTOCOLS => {
                pending.upgrade(response, client)
            }
            _ => pending.respond(response),
        }
    }

    fn route(&self, host: &str) -> Option<Route> {
        if let Some((service, lease)) = self.table.acquire(host) {
            return Some(Route {
                target: lease.target().addr().to_owned(),
                service: service.name,
                log_request_headers: service.log_request_headers,
                lease: Some(lease),
            });
        }
        let target = self.remote.as_ref()?.pick(host)?;
        Some(Route {
            service: "remote".to_owned(),
            target,
            log_request_headers: Vec::new(),
            lease: None,
        })
    }

    /// The request to send to `target`: same method, path and body, Host set
    /// to the routing host, the hop-by-hop headers dropped and the
    /// forwarding headers set.
    fn outgoing(
        &self,
        req: Request<Incoming>,
        target: &str,
        host: &str,
        peer: SocketAddr,
        upgrade: Option<HeaderValue>,
    ) -> Result<Request<Incoming>, http::Error> {
        let (mut parts, body) = req.into_parts();
        let path = parts.uri.path_and_query().map_or("/", PathAndQuery::as_str);
        parts.uri = Uri::builder()
            .scheme("http")
            .authority(target)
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
            // HTTP/2 has no Host header and may split Cookie; HTTP/1.1
            // wants one of each.
            join_cookies(headers);
        }
        // The backend sees the host the proxy routed by, never another: an
        // absolute URI's authority wins over the Host header, as in routing.
        if let Ok(value) = HeaderValue::from_str(host) {
            headers.insert(HOST, value);
        }

        let prior_for = self
            .trusted
            .then(|| joined(headers, &X_FORWARDED_FOR))
            .flatten();
        // A trusted proxy's scheme stands: the visitor's, not the hop's.
        let proto = match header(headers, &X_FORWARDED_PROTO) {
            "https" if self.trusted => "https",
            "http" if self.trusted => "http",
            _ if self.tls => "https",
            _ => "http",
        };
        for name in [
            FORWARDED,
            X_FORWARDED_FOR,
            X_FORWARDED_HOST,
            X_FORWARDED_PROTO,
        ] {
            headers.remove(name);
        }
        let peer_ip = peer.ip().to_string();
        let forwarded_for = match prior_for {
            Some(prior) => format!("{prior}, {peer_ip}"),
            None => peer_ip,
        };
        if let Ok(value) = HeaderValue::from_str(&forwarded_for) {
            headers.insert(X_FORWARDED_FOR, value);
        }
        if let Ok(value) = HeaderValue::from_str(host)
            && !host.is_empty()
        {
            headers.insert(X_FORWARDED_HOST, value);
        }
        headers.insert(X_FORWARDED_PROTO, HeaderValue::from_static(proto));

        Ok(Request::from_parts(parts, body))
    }

    /// The request's access line, everything but its outcome.
    fn access_line(
        &self,
        req: &Request<Incoming>,
        host: &str,
        peer: SocketAddr,
        route: &Route,
    ) -> AccessLine {
        let headers = req.headers();
        let peer_ip = peer.ip().to_string();
        let (client_ip, country, cf_ray) = if self.trusted {
            let first_for = header(headers, &X_FORWARDED_FOR)
                .split(',')
                .next()
                .unwrap_or_default()
                .trim();
            let client_ip = [header(headers, &CF_CONNECTING_IP).trim(), first_for]
                .into_iter()
                .find(|ip| !ip.is_empty())
                .map_or_else(|| peer_ip.clone(), str::to_owned);
            let country = header(headers, &CF_IPCOUNTRY).trim();
            let country = if country.eq_ignore_ascii_case("XX") {
                ""
            } else {
                country
            };
            (
                client_ip,
                country.to_owned(),
                header(headers, &CF_RAY).to_owned(),
            )
        } else {
            (peer_ip.clone(), String::new(), String::new())
        };
        let request_headers = route
            .log_request_headers
            .iter()
            .filter_map(|name| {
                let value = headers.get(name.as_str())?.to_str().ok()?;
                let key = format!("req_{}", name.to_ascii_lowercase().replace('-', "_"));
                (!value.is_empty()).then(|| (key, value.to_owned()))
            })
            .collect();

        AccessLine {
            time: String::new(),
            level: ACCESS_LEVEL.to_owned(),
            msg: ACCESS_MSG.to_owned(),
            service: route.service.clone(),
            target: route.target.clone(),
            host: host_only(host).to_owned(),
            path: req.uri().path().to_owned(),
            query: req.uri().query().unwrap_or_default().to_owned(),
            method: req.method().as_str().to_owned(),
            status: 0,
            duration: 0,
            remote_addr: peer_ip,
            client_ip,
            country,
            req_content_length: header(headers, &CONTENT_LENGTH).parse().unwrap_or(0),
            resp_content_length: 0,
            user_agent: header(headers, &USER_AGENT).to_owned(),
            proto: proto(req.version()).to_owned(),
            scheme: if self.tls { "https" } else { "http" }.to_owned(),
            cf_ray,
            request_headers,
        }
    }
}

/// Where one request goes.
struct Route {
    service: String,
    target: String,
    log_request_headers: Vec<String>,
    /// `None` for a remote route: another node's proxy drains its own.
    lease: Option<Lease>,
}

/// A request's access line waiting for its outcome, and its hold on the
/// target. Writing the line lets the target go.
struct Pending {
    log: AccessLog,
    line: AccessLine,
    start: Instant,
    lease: Option<Lease>,
}

impl Pending {
    fn write(mut self, status: u16, bytes: u64) {
        self.line.time = access_log::now();
        self.line.status = status;
        self.line.duration = u64::try_from(self.start.elapsed().as_nanos()).unwrap_or(u64::MAX);
        self.line.resp_content_length = bytes;
        self.log.write(&self.line);
        drop(self.lease);
    }
}

/// Holds a request's [`Pending`] until its response is ready. Dropped while
/// still holding it, the client went away first: 499.
struct Guard(Option<Pending>);

impl Guard {
    fn respond(mut self, response: Response<Incoming>) -> Response<ProxyBody> {
        let (mut parts, body) = response.into_parts();
        remove_hop_by_hop(&mut parts.headers);
        let body = ProxyBody {
            inner: Inner::Upstream(body),
            pending: self.0.take(),
            status: parts.status.as_u16(),
            bytes: 0,
        };
        Response::from_parts(parts, body)
    }

    fn respond_empty(mut self, status: StatusCode) -> Response<ProxyBody> {
        let body = ProxyBody {
            inner: Inner::Fixed(None),
            pending: self.0.take(),
            status: status.as_u16(),
            bytes: 0,
        };
        let mut response = Response::new(body);
        *response.status_mut() = status;
        response
    }

    /// Answers the client's 101 and joins the two upgraded connections. The
    /// access line is written, with status 101, once they close.
    fn upgrade(
        mut self,
        mut response: Response<Incoming>,
        client: OnUpgrade,
    ) -> Response<ProxyBody> {
        let upstream = hyper::upgrade::on(&mut response);
        let pending = self.0.take();
        tokio::spawn(async move {
            let sent = match tokio::try_join!(client, upstream) {
                Ok((client, upstream)) => {
                    let (mut client, mut upstream) = (TokioIo::new(client), TokioIo::new(upstream));
                    tokio::io::copy_bidirectional(&mut client, &mut upstream)
                        .await
                        .map_or(0, |(_, to_client)| to_client)
                }
                Err(err) => {
                    tracing::debug!(error = %report(&err), "upgrade failed");
                    0
                }
            };
            if let Some(pending) = pending {
                pending.write(StatusCode::SWITCHING_PROTOCOLS.as_u16(), sent);
            }
        });
        let (parts, _) = response.into_parts();
        Response::from_parts(parts, ProxyBody::empty())
    }
}

impl Drop for Guard {
    fn drop(&mut self) {
        if let Some(pending) = self.0.take() {
            pending.write(CLIENT_CLOSED, 0);
        }
    }
}

/// A response body: the backend's, streamed, or a fixed one. It counts the
/// bytes it hands on and writes the access line when it ends, or, dropped
/// before the end, with 499: the client went away mid-response.
pub struct ProxyBody {
    inner: Inner,
    pending: Option<Pending>,
    status: u16,
    bytes: u64,
}

enum Inner {
    Upstream(Incoming),
    /// Sent in one frame; `None` once sent, or for an empty body.
    Fixed(Option<Bytes>),
}

impl ProxyBody {
    fn empty() -> Self {
        Self::fixed(None)
    }

    fn fixed(bytes: Option<Bytes>) -> Self {
        Self {
            inner: Inner::Fixed(bytes),
            pending: None,
            status: 0,
            bytes: 0,
        }
    }

    fn finish(&mut self, status: u16) {
        if let Some(pending) = self.pending.take() {
            pending.write(status, self.bytes);
        }
    }
}

impl Body for ProxyBody {
    type Data = Bytes;
    type Error = hyper::Error;

    fn poll_frame(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
    ) -> Poll<Option<Result<Frame<Bytes>, hyper::Error>>> {
        let this = &mut *self;
        let frame = match &mut this.inner {
            Inner::Upstream(body) => ready!(Pin::new(body).poll_frame(cx)),
            Inner::Fixed(bytes) => bytes.take().map(|bytes| Ok(Frame::data(bytes))),
        };
        match &frame {
            Some(Ok(frame)) => {
                if let Some(data) = frame.data_ref() {
                    let len = u64::try_from(data.len()).unwrap_or(u64::MAX);
                    this.bytes = this.bytes.saturating_add(len);
                }
            }
            // The end, or the backend failed mid-body: either way the
            // status the client got stands.
            None | Some(Err(_)) => this.finish(this.status),
        }
        Poll::Ready(frame)
    }

    fn is_end_stream(&self) -> bool {
        match &self.inner {
            Inner::Upstream(body) => body.is_end_stream(),
            Inner::Fixed(bytes) => bytes.is_none(),
        }
    }

    fn size_hint(&self) -> SizeHint {
        match &self.inner {
            Inner::Upstream(body) => body.size_hint(),
            Inner::Fixed(bytes) => SizeHint::with_exact(
                bytes
                    .as_ref()
                    .map_or(0, |b| u64::try_from(b.len()).unwrap_or(u64::MAX)),
            ),
        }
    }
}

impl Drop for ProxyBody {
    fn drop(&mut self) {
        // A body that had nothing left to send (empty, HEAD, 204, 304) may be
        // dropped without being read to its end; that is not the client
        // going away.
        let status = if self.is_end_stream() {
            self.status
        } else {
            CLIENT_CLOSED
        };
        self.finish(status);
    }
}

/// 404 for a host the proxy doesn't serve. Not logged: it was never proxied.
fn not_found() -> Response<ProxyBody> {
    plain(StatusCode::NOT_FOUND, b"404 page not found\n")
}

/// 400 for a request whose host is ambiguous. Not logged: it was never
/// proxied.
fn bad_request() -> Response<ProxyBody> {
    plain(StatusCode::BAD_REQUEST, b"400 Bad Request\n")
}

/// A plain-text answer from the proxy itself.
fn plain(status: StatusCode, body: &'static [u8]) -> Response<ProxyBody> {
    let mut response = Response::new(ProxyBody::fixed(Some(Bytes::from_static(body))));
    *response.status_mut() = status;
    let headers = response.headers_mut();
    headers.insert(
        CONTENT_TYPE,
        HeaderValue::from_static("text/plain; charset=utf-8"),
    );
    headers.insert(
        HeaderName::from_static("x-content-type-options"),
        HeaderValue::from_static("nosniff"),
    );
    response
}

/// The host a request is for: the URI's authority (HTTP/2, or an absolute
/// URI), else the Host header.
fn request_host<B>(req: &Request<B>) -> &str {
    req.uri().authority().map_or_else(
        || header(req.headers(), &HOST),
        http::uri::Authority::as_str,
    )
}

/// The protocol an HTTP/1.1 request asks to switch to, when it asks.
fn upgrade_protocol<B>(req: &Request<B>) -> Option<HeaderValue> {
    if req.version() != Version::HTTP_11 || !list_has(req.headers(), &CONNECTION, "upgrade") {
        return None;
    }
    req.headers().get(UPGRADE).cloned()
}

/// Removes the hop-by-hop headers, including any the Connection header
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

/// Joins the Cookie headers into one, as HTTP/1.1 wants.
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

/// The first value of `name` as text; empty when absent or not text.
fn header<'a>(headers: &'a HeaderMap, name: &HeaderName) -> &'a str {
    headers
        .get(name)
        .and_then(|value| value.to_str().ok())
        .unwrap_or_default()
}

fn proto(version: Version) -> &'static str {
    match version {
        Version::HTTP_09 => "HTTP/0.9",
        Version::HTTP_10 => "HTTP/1.0",
        Version::HTTP_2 => "HTTP/2.0",
        Version::HTTP_3 => "HTTP/3.0",
        _ => "HTTP/1.1",
    }
}
