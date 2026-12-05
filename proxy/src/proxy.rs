//! The proxy: routes each request by host to its service's current target,
//! or on to another node's proxy, and logs it once it has finished.
//!
//! A request served by this node's copy of its service holds a [`Lease`] on
//! that target until its response body has been sent, or its WebSocket has
//! closed, so a deploy or remove can drain the old target before its
//! container stops. One served by another node's copy holds none here, and
//! is logged there.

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

/// nginx's status for a client that went away before its response was
/// sent. It is only ever logged: nobody is left to read it.
const CLIENT_CLOSED: u16 = 499;
/// The access line's service for a request sent on to another node's proxy.
const REMOTE_SERVICE: &str = "remote";

const X_FORWARDED_FOR: HeaderName = HeaderName::from_static("x-forwarded-for");
const X_FORWARDED_HOST: HeaderName = HeaderName::from_static("x-forwarded-host");
const X_FORWARDED_PROTO: HeaderName = HeaderName::from_static("x-forwarded-proto");
/// The visitor's address alone, as the access line has it: what many apps
/// read in place of the `X-Forwarded-For` chain.
const X_REAL_IP: HeaderName = HeaderName::from_static("x-real-ip");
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

/// What the proxy sends a backend: the client's body, streamed, and lent so
/// that a request whose connect failed can go to a second address.
type UpstreamBody = StallBody<Lent<Incoming>>;

/// The client for backends: HTTP/1.1, pooled, its connections capped.
pub type UpstreamClient = Client<Capped<HttpConnector>, UpstreamBody>;

/// How long a backend has to accept a connection, and how long a request
/// waits for one of the capped backend connections to free up.
const UPSTREAM_CONNECT_TIMEOUT: Duration = Duration::from_secs(10);
/// How long a backend has to answer with its response headers after it
/// last took part of the request: a hung backend gives back its
/// connections, and its client's, in bounded time. Generous for apps that
/// answer slowly on purpose: a long poll is held up to a minute or two
/// before its answer, an export or report may take minutes. SSE and
/// streamed responses send their headers first, and a body streamed after
/// them has no deadline, nor has an upload the backend keeps reading.
const UPSTREAM_RESPONSE_TIMEOUT: Duration = Duration::from_secs(300);
/// How long a request body may send nothing while its backend waits for
/// more, as nginx's `client_body_timeout`: a stalled upload gives back its
/// two connections, a slow one that keeps sending is never cut.
const REQUEST_BODY_STALL_TIMEOUT: Duration = Duration::from_secs(60);

/// How long an idle connection to a backend is kept for the next request:
/// under the 5s Node.js servers keep one and the 10s Meridian and another
/// node's proxy keep one, so no request goes out on a connection the
/// backend is closing.
const UPSTREAM_IDLE_TIMEOUT: Duration = Duration::from_secs(4);

/// The client for backends, its connections, idle ones included, each
/// holding one of `permits`.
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

/// One listener's proxy.
#[derive(Debug, Clone)]
pub struct Proxy {
    table: Arc<Table>,
    /// Where hosts this node doesn't serve go: only on the tunnel listener.
    remote: Option<Arc<Remote>>,
    /// The only services this listener serves, when not every one: the
    /// public listeners of a proxy run with `--edge-only`.
    only: Option<Arc<[String]>>,
    /// Which peers are a proxy the proxy trusts, a Cloudflare Tunnel
    /// connector or another node's proxy, whose forwarding headers count.
    trust: Arc<Trust>,
    /// This node's region, its hop in each request's trace.
    region: Arc<Region>,
    log: AccessLog,
    client: UpstreamClient,
}

/// Who a connection came from.
#[derive(Debug, Clone, Copy)]
pub struct Peer {
    pub addr: SocketAddr,
    /// Whether its forwarding headers count.
    pub trusted: bool,
}

impl Proxy {
    /// An untrusted plain-HTTP proxy with no remote routes.
    pub fn new(
        table: Arc<Table>,
        region: Arc<Region>,
        client: UpstreamClient,
        log: AccessLog,
    ) -> Self {
        Self {
            table,
            remote: None,
            only: None,
            trust: Arc::new(Trust::Nobody),
            region,
            log,
            client,
        }
    }

    #[must_use]
    pub fn trusting(mut self, trust: Trust) -> Self {
        self.trust = Arc::new(trust);
        self
    }

    #[must_use]
    pub fn with_remote(mut self, remote: Arc<Remote>) -> Self {
        self.remote = Some(remote);
        self
    }

    /// Serves only the services named in `only`, and answers 404 for the
    /// hosts of any other; every service when it names none.
    #[must_use]
    pub fn serving_only(mut self, only: &[String]) -> Self {
        self.only = (!only.is_empty()).then(|| only.into());
        self
    }

    /// The peer at `addr`, and whether this listener trusts it.
    pub async fn peer(&self, addr: SocketAddr) -> Peer {
        Peer {
            addr,
            trusted: self.trust.trusts(addr.ip()).await,
        }
    }

    /// Proxies one request from `peer`.
    pub async fn handle(&self, mut req: Request<Incoming>, peer: Peer) -> Response<ProxyBody> {
        let start = Instant::now();
        let trace = self.trace(req.headers(), peer);
        // Two Host headers would let the backend read a host other than the
        // one routed by.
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
        // Logs 499 if the client goes away before the response is ready,
        // which drops this future.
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

    /// The request's trace up to and including this node: started from
    /// Cloudflare's `CF-Ray` on the tunnel listener, from the trace of the
    /// node's proxy that sent it on the mesh listener, afresh otherwise.
    fn trace(&self, headers: &HeaderMap, peer: Peer) -> Option<HeaderValue> {
        let so_far = match (&*self.trust, peer.trusted) {
            (Trust::Connector(_), true) => Trace::from_cf_ray(header(headers, &CF_RAY)),
            (Trust::Mesh(_), true) => Trace::parse(header(headers, &X_MERIDIAN_TRACE)),
            _ => Trace::default(),
        };
        so_far.then(&self.region.get()).header()
    }

    /// Where a request for `host` goes: this node's own copy of the
    /// service, with a copy on another node to fall back to when this one
    /// can't be reached (on the tunnel listener, which has the remote
    /// routes); else a copy on another node. While this node's copy is
    /// taken as unreachable, the other node's copy comes first and this one
    /// is the fallback, so requests don't each wait on a connect bound to
    /// fail; such a request holds no lease on this node's copy unless it
    /// falls back to it. A host whose service this listener doesn't serve
    /// has no route here.
    fn route(&self, host: &str) -> Option<Route> {
        if let Some((service, lease)) = self.table.acquire(host) {
            if let Some(only) = &self.only
                && !only.contains(&service.name)
            {
                return None;
            }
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

    /// Sends `outgoing` to the route's target and, when that can't be
    /// reached and the route has a fallback, once more to the fallback: a
    /// request that never connected never left, nor did any of its body.
    /// Falling back to this node's copy, it leases the copy serving `host`
    /// now, which a deploy may have put in place meanwhile. Failures are
    /// logged and answered with their status: 408 for a client whose body
    /// stalled, 504 for a backend that never answered, else 502.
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

    /// Sends `req`, waiting for its response headers until the backend has
    /// gone [`UPSTREAM_RESPONSE_TIMEOUT`] since it last took part of the
    /// request, as `progress` has it.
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

    /// The request to send on as `to` says: same method, path and body,
    /// Host set to the routing host, the hop-by-hop headers dropped and the
    /// forwarding headers set, `X-Real-Ip` to the client's address, and the
    /// trace so far.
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
        // Cloudflare's say about the visitor stands only when Cloudflare
        // said it: anyone else's would reach the backend as if it had.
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

    /// The request's access line, everything but its outcome.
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

/// Where [`Proxy::outgoing`] sends a request, and what it tells it.
#[derive(Clone, Copy)]
struct Upstream<'a> {
    target: &'a str,
    /// The host routed by.
    host: &'a str,
    client_ip: &'a str,
    trace: Option<&'a HeaderValue>,
}

/// Why a request got no response from its backend.
enum Failure {
    Client(hyper_util::client::legacy::Error),
    /// The backend took too long to answer.
    TimedOut,
}

impl Failure {
    /// Whether the request never got a connection, and so never left.
    fn is_connect(&self) -> bool {
        matches!(self, Self::Client(err) if err.is_connect())
    }

    /// Whether the request reached its backend: `false` when the connect
    /// to it failed, `None` when the connect only waited in vain for one of
    /// the capped backend connections, which says nothing of the backend.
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

    /// The status to answer with, given how the request's body went.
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

/// Where one request goes.
struct Route {
    target: String,
    /// Where the request goes when its connect to `target` fails: another
    /// copy of the service.
    fallback: Option<String>,
    /// `None` for a remote route.
    service: Option<Arc<Service>>,
    /// This node's own copy of the service, the target or the fallback;
    /// `None` for a remote route.
    local: Option<Arc<Target>>,
    /// The lease on `local` while it is the target; `None` otherwise: a
    /// request going to another node's copy holds none here, as that
    /// node's proxy drains its own.
    lease: Option<Lease>,
}

impl Route {
    /// This node's own copy of the service, when `addr` is its address.
    fn local_at(&self, addr: &str) -> Option<&Target> {
        self.local.as_deref().filter(|local| local.addr() == addr)
    }

    /// The access line's service for the route's target: the service's own
    /// name at this node's copy, else [`REMOTE_SERVICE`], as the other
    /// node's proxy logs it under the service's name itself.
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

/// A request's access line waiting for its outcome, and its hold on the
/// target. Writing the line lets the target go.
struct Pending {
    log: AccessLog,
    line: AccessLine,
    start: Instant,
    /// Whether the request went to another node's copy, whose proxy
    /// stamps the response's trace.
    remote: bool,
    lease: Option<Lease>,
    trace: Option<HeaderValue>,
}

impl Pending {
    /// Sets the response's trace to the request's, unless another node's
    /// proxy served it and stamped its own, which goes further. An app's
    /// own trace never stands.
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

/// Holds a request's [`Pending`] until its response is ready. Dropped while
/// still holding it, the client went away first: 499.
struct Guard(Option<Pending>);

impl Guard {
    /// Logs the request as sent to `target`, under `service`, holding
    /// `lease` there in place of the lease it held: none when `target` is
    /// another node's copy.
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

    /// Answers the client's 101 and joins the two upgraded connections. The
    /// access line is written, with status 101, once they close.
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

/// `response` with `trace`, the request's.
fn traced(mut response: Response<ProxyBody>, trace: Option<&HeaderValue>) -> Response<ProxyBody> {
    if let Some(trace) = trace {
        response
            .headers_mut()
            .insert(X_MERIDIAN_TRACE, trace.clone());
    }
    response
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

/// `uri`'s path and query at `target`, over plain HTTP.
fn upstream_uri(uri: &Uri, target: &str) -> Result<Uri, http::Error> {
    let path = uri.path_and_query().map_or("/", PathAndQuery::as_str);
    Uri::builder()
        .scheme("http")
        .authority(target)
        .path_and_query(path)
        .build()
}

/// `body` as sent to a backend: lent, and failing once it stalls, as
/// `progress` notes.
fn upstream_body(body: Lent<Incoming>, progress: &Progress) -> UpstreamBody {
    StallBody::new(body, REQUEST_BODY_STALL_TIMEOUT, progress.clone())
}

/// A copy of the request `parts` describe, to send again, its body still to
/// come.
fn head(parts: &Parts) -> Request<()> {
    let mut req = Request::new(());
    parts.method.clone_into(req.method_mut());
    *req.version_mut() = parts.version;
    parts.uri.clone_into(req.uri_mut());
    parts.headers.clone_into(req.headers_mut());
    req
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
