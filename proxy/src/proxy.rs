//! A request holds a [`Lease`] on its local target until its body is sent, so a deploy can drain it.

use std::net::SocketAddr;
use std::pin::Pin;
use std::sync::Arc;
use std::task::{Context, Poll, ready};
use std::time::{Duration, Instant};

use bytes::Bytes;
use http::header::{
    CONNECTION, CONTENT_LENGTH, CONTENT_TYPE, FORWARDED, HOST, HeaderMap, HeaderName, HeaderValue,
    PROXY_AUTHENTICATE, PROXY_AUTHORIZATION, TE, TRAILER, TRANSFER_ENCODING, UPGRADE, USER_AGENT,
};
use http::request::Parts;
use http::uri::PathAndQuery;
use http::{Extensions, Request, Response, StatusCode, Uri, Version};
use hyper::body::{Body, Frame, Incoming, SizeHint};
use hyper::upgrade::OnUpgrade;
use hyper_util::client::legacy::Client;
use hyper_util::client::legacy::connect::HttpConnector;
use hyper_util::rt::{TokioExecutor, TokioIo, TokioTimer};
use meridian_proto::access::{ACCESS_LEVEL, ACCESS_MSG, AccessLine};
use tokio::sync::Semaphore;

use crate::access_log::{self, AccessLog};
use crate::remote::Remote;
use crate::service::Service;
use crate::table::{Lease, Table, Target, host_only};
use crate::trace::{Region, Trace, X_MERIDIAN_TRACE};
use crate::trust::Trust;
use crate::upstream::{Capped, Lent, Progress, Saturated, StallBody};
use meridian_proto::runtime::report;

/// nginx's status for a client gone before its response; only ever logged.
const CLIENT_CLOSED: u16 = 499;
const REMOTE_SERVICE: &str = "remote";

const X_FORWARDED_FOR: HeaderName = HeaderName::from_static("x-forwarded-for");
const X_FORWARDED_HOST: HeaderName = HeaderName::from_static("x-forwarded-host");
const X_FORWARDED_PROTO: HeaderName = HeaderName::from_static("x-forwarded-proto");
const X_REAL_IP: HeaderName = HeaderName::from_static("x-real-ip");
const CF_CONNECTING_IP: HeaderName = HeaderName::from_static("cf-connecting-ip");
const CF_IPCOUNTRY: HeaderName = HeaderName::from_static("cf-ipcountry");
const CF_RAY: HeaderName = HeaderName::from_static("cf-ray");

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

/// Lent so a request whose connect failed can go to a second address.
type UpstreamBody = StallBody<Lent<Incoming>>;

pub type UpstreamClient = Client<Capped<HttpConnector>, UpstreamBody>;

/// Also how long a request waits for a capped backend connection.
const UPSTREAM_CONNECT_TIMEOUT: Duration = Duration::from_secs(10);
/// Counted from when the backend last took part of the request; generous for long polls and slow exports.
const UPSTREAM_RESPONSE_TIMEOUT: Duration = Duration::from_secs(300);
/// As nginx's `client_body_timeout`: a stalled upload is cut, a slow one never is.
const REQUEST_BODY_STALL_TIMEOUT: Duration = Duration::from_secs(60);

/// Under Node's 5s and Meridian's 10s keep-alive, so no request goes out on a closing connection.
const UPSTREAM_IDLE_TIMEOUT: Duration = Duration::from_secs(4);

pub fn upstream_client(permits: Arc<Semaphore>) -> UpstreamClient {
    let mut connector = HttpConnector::new();
    connector.set_connect_timeout(Some(UPSTREAM_CONNECT_TIMEOUT));
    connector.set_keepalive(Some(Duration::from_secs(30)));
    connector.set_nodelay(true);
    Client::builder(TokioExecutor::new())
        .pool_timer(TokioTimer::new())
        .pool_idle_timeout(UPSTREAM_IDLE_TIMEOUT)
        .pool_max_idle_per_host(64)
        .build(Capped::new(connector, permits, UPSTREAM_CONNECT_TIMEOUT))
}

#[derive(Debug, Clone)]
pub struct Proxy {
    table: Arc<Table>,
    remote: Option<Arc<Remote>>,
    trust: Arc<Trust>,
    region: Arc<Region>,
    log: AccessLog,
    client: UpstreamClient,
}

#[derive(Debug, Clone, Copy)]
pub struct Peer {
    pub addr: SocketAddr,
    pub trusted: bool,
}

impl Proxy {
    pub fn new(
        table: Arc<Table>,
        region: Arc<Region>,
        client: UpstreamClient,
        log: AccessLog,
        trust: Trust,
    ) -> Self {
        Self {
            table,
            remote: None,
            trust: Arc::new(trust),
            region,
            log,
            client,
        }
    }

    #[must_use]
    pub fn with_remote(mut self, remote: Arc<Remote>) -> Self {
        self.remote = Some(remote);
        self
    }

    pub async fn peer(&self, addr: SocketAddr) -> Peer {
        Peer {
            addr,
            trusted: self.trust.trusts(addr.ip()).await,
        }
    }

    pub async fn handle(&self, mut req: Request<Incoming>, peer: Peer) -> Response<ProxyBody> {
        let start = Instant::now();
        let trace = self.trace(req.headers(), peer);
        // Two Host headers would let the backend read another host than the one routed by.
        if req.headers().get_all(HOST).iter().nth(1).is_some() {
            return traced(bad_request(), trace.as_ref());
        }
        let host = request_host(&req).to_owned();
        let Some(mut route) = self.route(&host) else {
            return traced(not_found(), trace.as_ref());
        };
        let mut line = Self::access_line(&req, &host, peer, &route);
        if let Some(trace) = trace.as_ref().and_then(|t| t.to_str().ok()) {
            trace.clone_into(&mut line.trace);
        }
        let client_ip = line.client_ip.clone();
        // Logs 499 if the client leaves before the response, which drops this future.
        let mut pending = Guard(Some(Pending {
            log: self.log.clone(),
            line,
            start,
            remote: route.local_at(&route.target).is_none(),
            lease: route.lease.take(),
            trace: trace.clone(),
        }));

        let upgrade = upgrade_protocol(&req);
        let client_upgrade = upgrade.is_some().then(|| hyper::upgrade::on(&mut req));
        let to = Upstream {
            target: &route.target,
            host: &host,
            client_ip: &client_ip,
            trace: trace.as_ref(),
        };
        let outgoing = match Self::outgoing(req, &to, peer, upgrade) {
            Ok(outgoing) => outgoing,
            Err(err) => {
                tracing::warn!(target = route.target, error = %report(&err), "invalid target");
                return pending.respond_empty(StatusCode::BAD_GATEWAY);
            }
        };
        let response = match self.send(outgoing, &route, &host, &mut pending).await {
            Ok(response) => response,
            Err(status) => return pending.respond_empty(status),
        };
        match client_upgrade {
            Some(client) if response.status() == StatusCode::SWITCHING_PROTOCOLS => {
                pending.upgrade(response, client)
            }
            _ => pending.respond(response),
        }
    }

    /// Starts from `CF-Ray` on the tunnel listener, the peer's trace on the mesh listener, else afresh.
    fn trace(&self, headers: &HeaderMap, peer: Peer) -> Option<HeaderValue> {
        let so_far = match (&*self.trust, peer.trusted) {
            (Trust::Connector(_), true) => Trace::from_cf_ray(header(headers, &CF_RAY)),
            (Trust::Mesh(_), true) => Trace::parse(header(headers, &X_MERIDIAN_TRACE)),
            _ => Trace::default(),
        };
        so_far
            .then(self.region.get().as_deref().map(String::as_str))
            .header()
    }

    /// While the local copy is down the remote one goes first, so requests don't wait on a failing connect.
    fn route(&self, host: &str) -> Option<Route> {
        if let Some((service, lease)) = self.table.acquire(host) {
            let local = Arc::clone(lease.target());
            let remote = self
                .remote
                .as_ref()
                .and_then(|remote| remote.pick(host))
                .map(|(target, _)| target);
            let (target, fallback, lease) = match remote {
                Some(remote) if local.is_unreachable() => {
                    (remote, Some(local.addr().to_owned()), None)
                }
                remote => (local.addr().to_owned(), remote, Some(lease)),
            };
            return Some(Route {
                target,
                fallback,
                service: Some(service),
                local: Some(local),
                lease,
            });
        }
        let (target, fallback) = self.remote.as_ref()?.pick(host)?;
        Some(Route {
            target,
            fallback,
            service: None,
            local: None,
            lease: None,
        })
    }

    /// Falls back only when the connect failed, so no body left yet.
    async fn send(
        &self,
        outgoing: Request<Incoming>,
        route: &Route,
        host: &str,
        pending: &mut Guard,
    ) -> Result<Response<Incoming>, StatusCode> {
        let sent =
            |target: &str, local: Option<&Target>, result: Result<Response<Incoming>, Failure>| {
                // Notes on this node's own copy whether the request reached it.
                match (
                    local,
                    result
                        .as_ref()
                        .map_or_else(Failure::reached, |_| Some(true)),
                ) {
                    (Some(local), Some(true)) => local.reached(),
                    (Some(local), Some(false)) => local.unreachable(),
                    _ => {}
                }
                result.inspect_err(|err| {
                    tracing::warn!(
                        service = route.service_name(),
                        target,
                        error = %err,
                        "proxy error",
                    );
                })
            };
        let (parts, body) = outgoing.into_parts();
        let again = route.fallback.as_ref().map(|_| head(&parts));
        let body = Lent::new(body);
        let kept = body.kept();
        let progress = Progress::start();
        let first = Request::from_parts(parts, upstream_body(body, &progress));
        let result = self.request(first, &progress).await;
        let err = match sent(&route.target, route.local_at(&route.target), result) {
            Ok(response) => return Ok(response),
            Err(err) => err,
        };
        let failed = err.status(&progress);
        let (Some(fallback), Some(mut again)) =
            (&route.fallback, again.filter(|_| err.is_connect()))
        else {
            return Err(failed);
        };
        let Some(body) = kept.take() else {
            return Err(failed);
        };
        let (fallback, lease) = if route.local_at(fallback).is_some() {
            let Some((_, lease)) = self.table.acquire(host) else {
                return Err(failed);
            };
            (lease.target().addr().to_owned(), Some(lease))
        } else {
            (fallback.clone(), None)
        };
        match upstream_uri(again.uri(), &fallback) {
            Ok(uri) => *again.uri_mut() = uri,
            Err(err) => {
                tracing::warn!(target = fallback, error = %report(&err), "invalid target");
                return Err(failed);
            }
        }
        let local = lease.as_ref().map(|lease| Arc::clone(lease.target()));
        let service = if lease.is_some() {
            route.service_name()
        } else {
            REMOTE_SERVICE
        };
        pending.retarget(&fallback, service, lease);
        let progress = Progress::start();
        let retry = again.map(|()| upstream_body(Lent::new(body), &progress));
        let result = self.request(retry, &progress).await;
        sent(&fallback, local.as_deref(), result).map_err(|err| err.status(&progress))
    }

    async fn request(
        &self,
        req: Request<UpstreamBody>,
        progress: &Progress,
    ) -> Result<Response<Incoming>, Failure> {
        let response = self.client.request(req);
        tokio::pin!(response);
        loop {
            let deadline = progress.at() + UPSTREAM_RESPONSE_TIMEOUT;
            tokio::select! {
                response = &mut response => return response.map_err(Failure::Client),
                () = tokio::time::sleep_until(deadline) => {
                    if progress.at() + UPSTREAM_RESPONSE_TIMEOUT <= tokio::time::Instant::now() {
                        return Err(Failure::TimedOut);
                    }
                }
            }
        }
    }

    fn outgoing(
        req: Request<Incoming>,
        to: &Upstream<'_>,
        peer: Peer,
        upgrade: Option<HeaderValue>,
    ) -> Result<Request<Incoming>, http::Error> {
        let Upstream {
            target,
            host,
            client_ip,
            trace,
        } = *to;
        let (mut parts, body) = req.into_parts();
        parts.uri = upstream_uri(&parts.uri, target)?;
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
        // An absolute URI's authority wins over Host, as in routing, so the backend sees the routed host.
        if let Ok(value) = HeaderValue::from_str(host) {
            headers.insert(HOST, value);
        }

        let prior_for = peer
            .trusted
            .then(|| joined(headers, &X_FORWARDED_FOR))
            .flatten();
        // A trusted proxy's scheme stands: the visitor's, not the hop's.
        let proto = match header(headers, &X_FORWARDED_PROTO) {
            "https" if peer.trusted => "https",
            _ => "http",
        };
        for name in [
            FORWARDED,
            X_FORWARDED_FOR,
            X_FORWARDED_HOST,
            X_FORWARDED_PROTO,
            X_REAL_IP,
        ] {
            headers.remove(name);
        }
        // Cloudflare's headers count only from Cloudflare; anyone else's would reach the backend as real.
        if !peer.trusted {
            for name in [CF_CONNECTING_IP, CF_IPCOUNTRY, CF_RAY] {
                headers.remove(name);
            }
        }
        let peer_ip = peer.addr.ip().to_string();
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
        if let Ok(value) = HeaderValue::from_str(client_ip) {
            headers.insert(X_REAL_IP, value);
        }
        headers.remove(X_MERIDIAN_TRACE);
        if let Some(trace) = trace {
            headers.insert(X_MERIDIAN_TRACE, trace.clone());
        }

        Ok(Request::from_parts(parts, body))
    }

    fn access_line(req: &Request<Incoming>, host: &str, peer: Peer, route: &Route) -> AccessLine {
        let headers = req.headers();
        let peer_ip = peer.addr.ip().to_string();
        let (client_ip, country, cf_ray) = if peer.trusted {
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
        AccessLine {
            time: String::new(),
            level: ACCESS_LEVEL.to_owned(),
            msg: ACCESS_MSG.to_owned(),
            service: route.logged_service().to_owned(),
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
            scheme: "http".to_owned(),
            cf_ray,
            trace: String::new(),
        }
    }
}

#[derive(Clone, Copy)]
struct Upstream<'a> {
    target: &'a str,
    host: &'a str,
    client_ip: &'a str,
    trace: Option<&'a HeaderValue>,
}

enum Failure {
    Client(hyper_util::client::legacy::Error),
    TimedOut,
}

impl Failure {
    fn is_connect(&self) -> bool {
        matches!(self, Self::Client(err) if err.is_connect())
    }

    /// `None` when it only waited for a capped backend connection, which says nothing of the backend.
    fn reached(&self) -> Option<bool> {
        let Self::Client(err) = self else {
            return Some(true);
        };
        if !err.is_connect() {
            return Some(true);
        }
        let mut source = std::error::Error::source(err);
        while let Some(cause) = source {
            if cause.is::<Saturated>() {
                return None;
            }
            source = cause.source();
        }
        Some(false)
    }

    fn status(&self, progress: &Progress) -> StatusCode {
        match self {
            _ if progress.stalled() => StatusCode::REQUEST_TIMEOUT,
            Self::Client(_) => StatusCode::BAD_GATEWAY,
            Self::TimedOut => StatusCode::GATEWAY_TIMEOUT,
        }
    }
}

impl std::fmt::Display for Failure {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::Client(err) => f.write_str(&report(err)),
            Self::TimedOut => write!(
                f,
                "no response within {UPSTREAM_RESPONSE_TIMEOUT:?} of the request"
            ),
        }
    }
}

struct Route {
    target: String,
    fallback: Option<String>,
    service: Option<Arc<Service>>,
    local: Option<Arc<Target>>,
    /// `None` for another node's copy: that node's proxy drains its own.
    lease: Option<Lease>,
}

impl Route {
    fn local_at(&self, addr: &str) -> Option<&Target> {
        self.local.as_deref().filter(|local| local.addr() == addr)
    }

    /// The other node's proxy logs it under the service's own name.
    fn logged_service(&self) -> &str {
        if self.local_at(&self.target).is_some() {
            self.service_name()
        } else {
            REMOTE_SERVICE
        }
    }

    fn service_name(&self) -> &str {
        self.service
            .as_ref()
            .map_or(REMOTE_SERVICE, |service| &service.name)
    }
}

/// Writing the line lets the target go.
struct Pending {
    log: AccessLog,
    line: AccessLine,
    start: Instant,
    remote: bool,
    lease: Option<Lease>,
    trace: Option<HeaderValue>,
}

impl Pending {
    /// Another node's proxy's trace goes further, so it stands; an app's own never does.
    fn stamp(&self, headers: &mut HeaderMap) {
        if self.remote && headers.contains_key(X_MERIDIAN_TRACE) {
            return;
        }
        headers.remove(X_MERIDIAN_TRACE);
        if let Some(trace) = &self.trace {
            headers.insert(X_MERIDIAN_TRACE, trace.clone());
        }
    }

    fn write(mut self, status: u16, bytes: u64) {
        self.line.time = access_log::now();
        self.line.status = status;
        self.line.duration = u64::try_from(self.start.elapsed().as_nanos()).unwrap_or(u64::MAX);
        self.line.resp_content_length = bytes;
        self.log.write(&self.line);
        drop(self.lease);
    }
}

/// Dropped while still holding it means the client went away first: 499.
struct Guard(Option<Pending>);

impl Guard {
    fn retarget(&mut self, target: &str, service: &str, lease: Option<Lease>) {
        if let Some(pending) = &mut self.0 {
            target.clone_into(&mut pending.line.target);
            service.clone_into(&mut pending.line.service);
            pending.remote = lease.is_none();
            pending.lease = lease;
        }
    }

    fn respond(mut self, response: Response<Incoming>) -> Response<ProxyBody> {
        let (mut parts, body) = response.into_parts();
        remove_hop_by_hop(&mut parts.headers);
        let pending = self.0.take();
        if let Some(pending) = &pending {
            pending.stamp(&mut parts.headers);
        }
        let body = ProxyBody {
            inner: Inner::Upstream(body),
            pending,
            status: parts.status.as_u16(),
            bytes: 0,
        };
        Response::from_parts(parts, body)
    }

    fn respond_empty(mut self, status: StatusCode) -> Response<ProxyBody> {
        let pending = self.0.take();
        let mut headers = HeaderMap::new();
        if let Some(pending) = &pending {
            pending.stamp(&mut headers);
        }
        let body = ProxyBody {
            inner: Inner::Fixed(None),
            pending,
            status: status.as_u16(),
            bytes: 0,
        };
        let mut response = Response::new(body);
        *response.status_mut() = status;
        *response.headers_mut() = headers;
        response
    }

    /// The access line is written, with 101, once both sides close.
    fn upgrade(
        mut self,
        mut response: Response<Incoming>,
        client: OnUpgrade,
    ) -> Response<ProxyBody> {
        let upstream = hyper::upgrade::on(&mut response);
        let pending = self.0.take();
        if let Some(pending) = &pending {
            pending.stamp(response.headers_mut());
        }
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

/// Dropped before the end means the client went away mid-response: 499.
pub struct ProxyBody {
    inner: Inner,
    pending: Option<Pending>,
    status: u16,
    bytes: u64,
}

enum Inner {
    Upstream(Incoming),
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
            // The end, or the backend failed mid-body: either way the client's status stands.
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
        // An empty body (HEAD, 204, 304) may be dropped unread; that isn't the client leaving.
        let status = if self.is_end_stream() {
            self.status
        } else {
            CLIENT_CLOSED
        };
        self.finish(status);
    }
}

fn traced(mut response: Response<ProxyBody>, trace: Option<&HeaderValue>) -> Response<ProxyBody> {
    if let Some(trace) = trace {
        response
            .headers_mut()
            .insert(X_MERIDIAN_TRACE, trace.clone());
    }
    response
}

/// Not logged: never proxied.
fn not_found() -> Response<ProxyBody> {
    plain(StatusCode::NOT_FOUND, b"404 page not found\n")
}

/// Not logged: never proxied.
fn bad_request() -> Response<ProxyBody> {
    plain(StatusCode::BAD_REQUEST, b"400 Bad Request\n")
}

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

fn request_host<B>(req: &Request<B>) -> &str {
    req.uri().authority().map_or_else(
        || header(req.headers(), &HOST),
        http::uri::Authority::as_str,
    )
}

fn upstream_uri(uri: &Uri, target: &str) -> Result<Uri, http::Error> {
    let path = uri.path_and_query().map_or("/", PathAndQuery::as_str);
    Uri::builder()
        .scheme("http")
        .authority(target)
        .path_and_query(path)
        .build()
}

fn upstream_body(body: Lent<Incoming>, progress: &Progress) -> UpstreamBody {
    StallBody::new(body, REQUEST_BODY_STALL_TIMEOUT, progress.clone())
}

fn head(parts: &Parts) -> Request<()> {
    let mut req = Request::new(());
    parts.method.clone_into(req.method_mut());
    *req.version_mut() = parts.version;
    parts.uri.clone_into(req.uri_mut());
    parts.headers.clone_into(req.headers_mut());
    req
}

fn upgrade_protocol<B>(req: &Request<B>) -> Option<HeaderValue> {
    if req.version() != Version::HTTP_11 || !list_has(req.headers(), &CONNECTION, "upgrade") {
        return None;
    }
    req.headers().get(UPGRADE).cloned()
}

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

fn list_has(headers: &HeaderMap, name: &HeaderName, token: &str) -> bool {
    headers
        .get_all(name)
        .iter()
        .filter_map(|value| value.to_str().ok())
        .flat_map(|value| value.split(','))
        .any(|item| item.trim().eq_ignore_ascii_case(token))
}

fn joined(headers: &HeaderMap, name: &HeaderName) -> Option<String> {
    let values: Vec<&str> = headers
        .get_all(name)
        .iter()
        .filter_map(|value| value.to_str().ok())
        .collect();
    (!values.is_empty()).then(|| values.join(", "))
}

fn header<'a>(headers: &'a HeaderMap, name: &HeaderName) -> &'a str {
    headers
        .get(name)
        .and_then(|value| value.to_str().ok())
        .unwrap_or_default()
}

fn proto(version: Version) -> &'static str {
    match version {
        Version::HTTP_10 => "HTTP/1.0",
        _ => "HTTP/1.1",
    }
}
