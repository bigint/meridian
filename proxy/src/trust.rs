//! Any container on the `meridian` network can reach the listeners, so only peers known by address are served.

use std::collections::HashSet;
use std::net::IpAddr;
use std::sync::Arc;
use std::time::Duration;

use arc_swap::ArcSwap;
use meridian_proto::container::CONNECTOR_NAME;
use meridian_proto::proxy::Peers;
use tokio::sync::Mutex;
use tokio::time::Instant;

/// A replaced connector's old address may go to another container: known only this long
/// without a lookup that finds it.
const MAX_AGE: Duration = Duration::from_secs(5);
/// So connections from other containers can't keep the resolver busy.
const MIN_INTERVAL: Duration = Duration::from_secs(1);
const LOOKUP_TIMEOUT: Duration = Duration::from_secs(2);
/// Docker's resolver fails for moments at a time, and a connector turned away serves no one; but
/// a removed connector is not found either, and its address may soon be another container's.
const KEPT_UNSEEN: Duration = Duration::from_secs(15);

#[derive(Debug)]
pub enum Trust {
    Connector(Connector),
    Peers(Arc<TrustedPeers>),
}

impl Trust {
    pub async fn trusts(&self, peer: IpAddr) -> bool {
        match self {
            Self::Connector(connector) => connector.is(peer).await,
            Self::Peers(peers) => peers.has(peer),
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
    found_at: Option<Instant>,
}

impl Resolved {
    /// `None` is a lookup that failed, which says nothing of where the connector is.
    fn learn(&mut self, looked: Option<Vec<IpAddr>>, now: Instant) {
        match looked {
            Some(addrs) => {
                self.addrs = addrs;
                self.found_at = Some(now);
            }
            None if self
                .found_at
                .is_none_or(|at| now.duration_since(at) > KEPT_UNSEEN) =>
            {
                self.addrs.clear();
            }
            None => {}
        }
        self.at = Some(now);
    }
}

impl Resolved {
    /// The answer without a lookup, or `None` when one is due.
    fn known(&self, peer: IpAddr, now: Instant) -> Option<bool> {
        // From when it was last found: a failed lookup since says nothing new.
        let found = self.found_at.map(|at| now.duration_since(at));
        if found.is_some_and(|found| found < MAX_AGE) && self.addrs.contains(&peer) {
            return Some(true);
        }
        let age = self.at.map(|at| now.duration_since(at));
        // Too soon for another lookup: what the last one left stands, kept addresses included.
        if age.is_some_and(|age| age < MIN_INTERVAL) {
            return Some(self.addrs.contains(&peer));
        }
        None
    }
}

impl Connector {
    async fn is(&self, peer: IpAddr) -> bool {
        let peer = peer.to_canonical();
        let mut resolved = self.resolved.lock().await;
        if let Some(known) = resolved.known(peer, Instant::now()) {
            return known;
        }
        let looked = lookup(CONNECTOR_NAME).await;
        resolved.learn(looked, Instant::now());
        resolved.addrs.contains(&peer)
    }
}

/// A fresh proxy trusts none until meridian-node sets them, right after making it.
#[derive(Debug, Default)]
pub struct TrustedPeers {
    addrs: ArcSwap<HashSet<IpAddr>>,
}

impl TrustedPeers {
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

async fn lookup(host: &str) -> Option<Vec<IpAddr>> {
    match tokio::time::timeout(LOOKUP_TIMEOUT, tokio::net::lookup_host((host, 0))).await {
        Ok(Ok(addrs)) => Some(addrs.map(|addr| addr.ip().to_canonical()).collect()),
        Ok(Err(_)) | Err(_) => None,
    }
}
