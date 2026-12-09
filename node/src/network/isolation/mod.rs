// Who may reach whom among containers: a container reaches its own project's, on any node, and the proxy.

use std::collections::{BTreeMap, BTreeSet};
use std::net::Ipv4Addr;

use uuid::Uuid;

#[cfg(any(target_os = "linux", test))]
mod rules;

#[cfg(target_os = "linux")]
pub(super) use self::rules::{FORWARD, KEEP, SERVERS, interface};

/// What the rules are written from; equal values write the same rules.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Isolation {
    /// This server's containers' subnet.
    pub subnet: Option<String>,
    /// Every other node's containers' subnet.
    pub others: BTreeSet<String>,
    /// The private network's interface; none for a server alone.
    pub interface: Option<String>,
    /// Every server's private address.
    pub servers: BTreeSet<Ipv4Addr>,
    /// This server's proxy.
    pub proxies: BTreeSet<Ipv4Addr>,
    /// Other servers' proxies.
    pub peers: BTreeSet<Ipv4Addr>,
    /// This server's containers, each with its project.
    pub local: BTreeMap<Ipv4Addr, Uuid>,
    /// Other servers' containers, by project.
    pub remote: BTreeMap<Uuid, BTreeSet<Ipv4Addr>>,
}

impl Isolation {
    /// Addresses here that, in `next`, are gone or belong to another project.
    pub(super) fn left(&self, next: &Self) -> Vec<Ipv4Addr> {
        self.local
            .iter()
            .filter(|&(address, project)| next.local.get(address) != Some(project))
            .map(|(&address, _)| address)
            .collect()
    }
}
