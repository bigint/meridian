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

#[cfg(test)]
mod tests {
    use super::*;

    const CONNECTOR: IpAddr = IpAddr::V4(std::net::Ipv4Addr::new(10, 0, 4, 9));
    const OTHER: IpAddr = IpAddr::V4(std::net::Ipv4Addr::new(10, 0, 4, 10));

    #[test]
    fn a_lookup_that_answers_replaces_what_was_known() {
        let start = Instant::now();
        let mut resolved = Resolved::default();
        resolved.learn(Some(vec![CONNECTOR]), start);
        resolved.learn(Some(vec![OTHER]), start + MAX_AGE);
        assert_eq!(resolved.addrs, vec![OTHER]);
    }

    /// Docker's resolver failing for a moment must not turn the connector away.
    #[test]
    fn a_failed_lookup_keeps_the_connector_it_knew() {
        let start = Instant::now();
        let mut resolved = Resolved::default();
        resolved.learn(Some(vec![CONNECTOR]), start);
        resolved.learn(None, start + MAX_AGE);
        assert_eq!(resolved.addrs, vec![CONNECTOR]);
    }

    /// Between lookups a connector the proxy still keeps is let in on every connection, not only
    /// the one that made the lookup.
    #[test]
    fn a_kept_connector_is_trusted_on_every_connection_while_lookups_fail() {
        let start = Instant::now();
        let mut resolved = Resolved::default();
        resolved.learn(Some(vec![CONNECTOR]), start);
        let later = start + MAX_AGE + Duration::from_millis(100);
        assert!(trusted_at(&mut resolved, CONNECTOR, later, None));
        assert!(trusted_at(
            &mut resolved,
            CONNECTOR,
            later + Duration::from_millis(10),
            None
        ));
        assert!(!trusted_at(
            &mut resolved,
            OTHER,
            later + Duration::from_millis(20),
            None
        ));
    }

    /// Whether the peer is trusted at `at`, looking it up as the proxy would; `found` answers each lookup.
    fn trusted_at(
        resolved: &mut Resolved,
        peer: IpAddr,
        at: Instant,
        found: Option<Vec<IpAddr>>,
    ) -> bool {
        if let Some(known) = resolved.known(peer, at) {
            return known;
        }
        resolved.learn(found, at);
        resolved.addrs.contains(&peer)
    }

    /// Once removed, its address may go to another container: lookups failing every second must
    /// not keep it trusted past the grace.
    #[test]
    fn a_removed_connectors_address_is_trusted_no_longer_than_the_grace() {
        let start = Instant::now();
        let mut resolved = Resolved::default();
        assert!(trusted_at(
            &mut resolved,
            CONNECTOR,
            start,
            Some(vec![CONNECTOR])
        ));
        let mut last_trusted = start;
        for second in 1..=300 {
            let at = start + Duration::from_secs(second);
            if trusted_at(&mut resolved, CONNECTOR, at, None) {
                last_trusted = at;
            }
        }
        let trusted_for = last_trusted - start;
        assert!(trusted_for <= Duration::from_secs(15), "{trusted_for:?}");
    }

    #[test]
    fn a_connector_found_moments_ago_is_trusted_without_a_lookup() {
        let start = Instant::now();
        let mut resolved = Resolved::default();
        resolved.learn(Some(vec![CONNECTOR]), start);
        assert_eq!(
            resolved.known(CONNECTOR, start + Duration::from_millis(500)),
            Some(true)
        );
    }

    /// Its address may by then be another container's.
    #[test]
    fn a_connector_no_lookup_finds_is_forgotten_after_the_grace() {
        let start = Instant::now();
        let mut resolved = Resolved::default();
        resolved.learn(Some(vec![CONNECTOR]), start);
        resolved.learn(None, start + KEPT_UNSEEN + Duration::from_secs(1));
        assert_eq!(resolved.addrs, Vec::<IpAddr>::new());
    }
}
