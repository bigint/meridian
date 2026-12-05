//! Whose forwarding headers a listener believes: `X-Forwarded-For`,
//! `X-Forwarded-Proto` and Cloudflare's `CF-Connecting-IP`, `CF-IPCountry`
//! and `CF-Ray`. Every container on the `meridian` network can reach the
//! proxy's listeners, so a listener trusts a connection by its peer's
//! address, never by the listener alone.

use std::collections::HashSet;
use std::net::IpAddr;
use std::sync::Arc;
use std::time::Duration;

use arc_swap::ArcSwap;
use meridian_proto::container::CONNECTOR_NAME;
use meridian_proto::proxy::Peers;
use tokio::sync::Mutex;
use tokio::time::Instant;

/// How long a resolved address stands before it is looked up again: the
/// connector gets a new address when meridian-node replaces it, and its old
/// one may go to another container.
const MAX_AGE: Duration = Duration::from_secs(30);
/// How soon after a lookup a peer it didn't list may cause another, so
/// connections from other containers can't keep the resolver busy.
const MIN_INTERVAL: Duration = Duration::from_secs(1);
const LOOKUP_TIMEOUT: Duration = Duration::from_secs(2);

/// Whose forwarding headers a listener believes.
#[derive(Debug)]
pub enum Trust {
    /// Nobody's: the peer is the visitor.
    Nobody,
    /// The Cloudflare Tunnel connector's alone.
    Connector(Connector),
    /// Other nodes' proxies', on the mesh listener: see [`MeshPeers`].
    Mesh(Arc<MeshPeers>),
}

impl Trust {
    /// Whether a connection from `peer` is believed.
    pub async fn trusts(&self, peer: IpAddr) -> bool {
        match self {
            Self::Nobody => false,
            Self::Connector(connector) => connector.is(peer).await,
            Self::Mesh(peers) => peers.has(peer),
        }
    }
}

/// The connectors' addresses, looked up by their network alias: two while
/// meridian-node replaces one.
#[derive(Debug, Default)]
pub struct Connector {
    resolved: Mutex<Resolved>,
}

#[derive(Debug, Default)]
struct Resolved {
    addrs: Vec<IpAddr>,
    /// When `addrs` was looked up; `None` before the first lookup.
    at: Option<Instant>,
}

impl Connector {
    /// Whether `peer` is the connector: one of its addresses, looked up
    /// again when stale or when `peer` isn't among them.
    async fn is(&self, peer: IpAddr) -> bool {
        let peer = peer.to_canonical();
        let mut resolved = self.resolved.lock().await;
        let age = resolved.at.map(|at| at.elapsed());
        if age.is_some_and(|age| age < MAX_AGE) && resolved.addrs.contains(&peer) {
            return true;
        }
        if age.is_some_and(|age| age < MIN_INTERVAL) {
            return false;
        }
        resolved.addrs = lookup(CONNECTOR_NAME).await;
        resolved.at = Some(Instant::now());
        resolved.addrs.contains(&peer)
    }
}

/// The addresses other nodes' proxies forward from, as meridian-node last
/// set them. A fresh proxy trusts none until meridian-node sets them, which
/// it does as soon as it has made the proxy.
#[derive(Debug, Default)]
pub struct MeshPeers {
    addrs: ArcSwap<HashSet<IpAddr>>,
}

impl MeshPeers {
    /// Peers as saved.
    pub fn new(saved: Peers) -> Self {
        let peers = Self::default();
        peers.set(saved);
        peers
    }

    /// Replaces the peers.
    pub fn set(&self, peers: Peers) {
        let addrs = peers.into_iter().map(|addr| addr.to_canonical()).collect();
        self.addrs.store(Arc::new(addrs));
    }

    /// The peers, sorted.
    pub fn get(&self) -> Peers {
        let mut peers: Peers = self.addrs.load().iter().copied().collect();
        peers.sort_unstable();
        peers
    }

    fn has(&self, peer: IpAddr) -> bool {
        self.addrs.load().contains(&peer.to_canonical())
    }
}

/// `host`'s addresses; none when it doesn't resolve, as when this node runs
/// no connector.
async fn lookup(host: &str) -> Vec<IpAddr> {
    match tokio::time::timeout(LOOKUP_TIMEOUT, tokio::net::lookup_host((host, 0))).await {
        Ok(Ok(addrs)) => addrs.map(|addr| addr.ip().to_canonical()).collect(),
        Ok(Err(_)) | Err(_) => Vec::new(),
    }
}
