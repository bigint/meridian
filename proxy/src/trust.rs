//! Any container on the `meridian` network can reach the listeners, so trust goes by peer address.

use std::collections::HashSet;
use std::net::IpAddr;
use std::sync::Arc;
use std::time::Duration;

use arc_swap::ArcSwap;
use meridian_proto::container::CONNECTOR_NAME;
use meridian_proto::proxy::Peers;
use tokio::sync::Mutex;
use tokio::time::Instant;

/// A replaced connector's old address may go to another container.
const MAX_AGE: Duration = Duration::from_secs(30);
/// So connections from other containers can't keep the resolver busy.
const MIN_INTERVAL: Duration = Duration::from_secs(1);
const LOOKUP_TIMEOUT: Duration = Duration::from_secs(2);

#[derive(Debug)]
pub enum Trust {
    Connector(Connector),
    Mesh(Arc<MeshPeers>),
}

impl Trust {
    pub async fn trusts(&self, peer: IpAddr) -> bool {
        match self {
            Self::Connector(connector) => connector.is(peer).await,
            Self::Mesh(peers) => peers.has(peer),
        }
    }
}

/// Two while meridian-node replaces one.
#[derive(Debug, Default)]
pub struct Connector {
    resolved: Mutex<Resolved>,
}

#[derive(Debug, Default)]
struct Resolved {
    addrs: Vec<IpAddr>,
    at: Option<Instant>,
}

impl Connector {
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

/// A fresh proxy trusts none until meridian-node sets them, right after making it.
#[derive(Debug, Default)]
pub struct MeshPeers {
    addrs: ArcSwap<HashSet<IpAddr>>,
}

impl MeshPeers {
    pub fn new(saved: Peers) -> Self {
        let peers = Self::default();
        peers.set(saved);
        peers
    }

    pub fn set(&self, peers: Peers) {
        let addrs = peers.into_iter().map(|addr| addr.to_canonical()).collect();
        self.addrs.store(Arc::new(addrs));
    }

    pub fn get(&self) -> Peers {
        let mut peers: Peers = self.addrs.load().iter().copied().collect();
        peers.sort_unstable();
        peers
    }

    fn has(&self, peer: IpAddr) -> bool {
        self.addrs.load().contains(&peer.to_canonical())
    }
}

async fn lookup(host: &str) -> Vec<IpAddr> {
    match tokio::time::timeout(LOOKUP_TIMEOUT, tokio::net::lookup_host((host, 0))).await {
        Ok(Ok(addrs)) => addrs.map(|addr| addr.ip().to_canonical()).collect(),
        Ok(Err(_)) | Err(_) => Vec::new(),
    }
}
