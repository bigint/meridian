//! A request holds a [`Lease`](crate::table::Lease) on its local target until its body is sent, so a deploy can drain it.

mod body;
mod forward;
mod headers;
mod route;
mod send;

use std::net::SocketAddr;
use std::sync::Arc;
use std::time::{Duration, Instant};

use http::header::{HOST, HeaderMap, HeaderValue};
use http::{Request, Response, StatusCode};
use hyper::body::Incoming;
use hyper_util::client::legacy::Client;
use hyper_util::client::legacy::connect::HttpConnector;
use hyper_util::rt::{TokioExecutor, TokioTimer};
use tokio::sync::Semaphore;

use crate::access_log::AccessLog;
use crate::remote::Remote;
use crate::table::Table;
use crate::trace::{Region, Trace, X_MERIDIAN_TRACE};
use crate::trust::Trust;
use crate::upstream::{Capped, Lent, StallBody};
use meridian_proto::runtime::report;

pub use body::ProxyBody;
use body::{Guard, Pending, bad_request, not_found, traced};
use forward::Upstream;
use headers::{CF_RAY, header, request_host, upgrade_protocol};

const REMOTE_SERVICE: &str = "remote";

/// Lent so a request whose connect failed can go to a second address.
type UpstreamBody = StallBody<Lent<Incoming>>;

pub type UpstreamClient = Client<Capped<HttpConnector>, UpstreamBody>;

/// Also how long a request waits for a capped backend connection.
const UPSTREAM_CONNECT_TIMEOUT: Duration = Duration::from_secs(10);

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

    /// Whether this listener serves `peer` at all: the connector on the tunnel's, other nodes' proxies on the peer listener.
    pub async fn trusts(&self, peer: SocketAddr) -> bool {
        self.trust.trusts(peer.ip()).await
    }

    /// Only for a peer this listener [`trusts`](Self::trusts), whose forwarding headers so count.
    pub async fn handle(
        &self,
        mut req: Request<Incoming>,
        peer: SocketAddr,
    ) -> Response<ProxyBody> {
        let start = Instant::now();
        let trace = self.trace(req.headers());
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

    /// Starts from `CF-Ray` on the tunnel listener, the peer's trace on the peer listener.
    fn trace(&self, headers: &HeaderMap) -> Option<HeaderValue> {
        let so_far = match &*self.trust {
            Trust::Connector(_) => Trace::from_cf_ray(header(headers, &CF_RAY)),
            Trust::Peers(_) => Trace::parse(header(headers, &X_MERIDIAN_TRACE)),
        };
        so_far
            .then(self.region.get().as_deref().map(String::as_str))
            .header()
    }
}
