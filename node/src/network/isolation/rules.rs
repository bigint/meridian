//! The iptables rules written from an [`Isolation`].

use std::collections::{BTreeMap, BTreeSet};
use std::net::Ipv4Addr;

use meridian_proto::node::REGISTRY_PORT;
use uuid::Uuid;

use super::Isolation;
use crate::network::{CONTAINER_RANGE, NETWORK, PRIVATE_RANGES};

pub(in crate::network) const FORWARD: &str = "MERIDIAN-FORWARD";
const PROJECTS: &str = "MERIDIAN-PROJECTS";
const PROJECT_PREFIX: &str = "MERIDIAN-P-";
const ARRIVALS: &str = "MERIDIAN-ARRIVALS";
const ARRIVAL_PREFIX: &str = "MERIDIAN-A-";
const CLAIMED: &str = "MERIDIAN-CLAIMED";
/// In `mangle` PREROUTING: what reaches a server's own address.
pub(in crate::network) const SERVERS: &str = "MERIDIAN-PREROUTING";
/// In `nat` POSTROUTING: what keeps a container's own address.
pub(in crate::network) const KEEP: &str = "MERIDIAN-POSTROUTING";

impl Isolation {
    /// What `iptables-restore --noflush` reads, so no packet meets half the rules. `stale` are
    /// chains of projects no longer here, removed.
    ///
    /// The forwarding chain goes in `mangle` too: Tailscale and NetBird accept their interface's
    /// traffic at the top of `filter` FORWARD, before Docker's chain.
    pub(in crate::network) fn rules(&self, stale: &[String]) -> String {
        let private = self.interface.as_deref();
        let others: Vec<String> = self.others.iter().filter_map(|s| range(s)).collect();
        let forward = self.forward_rules(stale, private, &others);
        let mut lines = vec!["*mangle".to_owned()];
        lines.extend(self.servers_rules(private));
        lines.extend(forward.iter().cloned());
        lines.push("COMMIT".to_owned());
        lines.extend(keep_rules(private, &others));
        lines.push("*filter".to_owned());
        lines.extend(forward);
        lines.push("COMMIT".to_owned());
        lines.join("\n") + "\n"
    }

    fn forward_rules(
        &self,
        stale: &[String],
        private: Option<&str>,
        others: &[String],
    ) -> Vec<String> {
        let all = CONTAINER_RANGE;
        let mut lines = Vec::new();
        let projects = self.projects();
        let chains = [
            FORWARD.to_owned(),
            PROJECTS.to_owned(),
            ARRIVALS.to_owned(),
            CLAIMED.to_owned(),
        ];
        let arrivals = projects.keys().map(|name| arrival(name));
        let declared: Vec<String> = chains
            .into_iter()
            .chain(projects.keys().cloned())
            .chain(arrivals)
            .chain(stale.iter().cloned())
            .collect();
        for name in &declared {
            lines.push(format!(":{name} - [0:0]"));
        }

        lines.push(format!(
            "-A {FORWARD} -d {all} -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT"
        ));
        for proxy in &self.proxies {
            lines.push(format!("-A {FORWARD} -s {proxy}/32 -d {all} -j ACCEPT"));
            lines.push(format!("-A {FORWARD} -s {all} -d {proxy}/32 -j ACCEPT"));
        }
        // From the private network: servers, their proxies, and other nodes' containers of the
        // same project. Nothing else.
        if let Some(private) = private {
            for source in self.servers.iter().chain(&self.peers) {
                lines.push(format!(
                    "-A {FORWARD} -s {source}/32 -d {all} -i {private} -j ACCEPT"
                ));
            }
            for subnet in others {
                lines.push(format!(
                    "-A {FORWARD} -s {subnet} -d {all} -i {private} -j {ARRIVALS}"
                ));
            }
            lines.push(format!("-A {FORWARD} -d {all} -i {private} -j DROP"));
        }
        lines.push(format!("-A {FORWARD} -s {all} -d {all} -j {PROJECTS}"));
        let subnet = self.subnet.as_deref().and_then(range);
        for subnet in subnet.iter().chain(others) {
            lines.push(format!("-A {FORWARD} -s {all} -d {subnet} -j DROP"));
        }
        // Past its project and the proxy, an app opens nothing private: not the LAN, the private
        // network or cloud metadata. Replies to who reached it still go. By bridge, not source,
        // which can be forged.
        for range in PRIVATE_RANGES {
            lines.push(format!(
                "-A {FORWARD} -i {NETWORK} -d {range} -m conntrack ! --ctstate RELATED,ESTABLISHED -j DROP"
            ));
        }

        for (name, (here, everyone)) in &projects {
            let arrival = arrival(name);
            for address in here {
                lines.push(format!("-A {PROJECTS} -s {address}/32 -j {name}"));
                lines.push(format!("-A {ARRIVALS} -d {address}/32 -j {arrival}"));
            }
            for address in everyone {
                lines.push(format!("-A {name} -d {address}/32 -j ACCEPT"));
            }
            for address in everyone.difference(here) {
                lines.push(format!("-A {arrival} -s {address}/32 -j ACCEPT"));
            }
            lines.push(format!("-A {arrival} -j {CLAIMED}"));
        }
        // A container another node started since Meridian last said is let in.
        let claimed: BTreeSet<&Ipv4Addr> = self.remote.values().flatten().collect();
        for address in claimed {
            lines.push(format!("-A {CLAIMED} -s {address}/32 -j DROP"));
        }
        lines.push(format!("-A {CLAIMED} -j ACCEPT"));
        for name in stale {
            lines.push(format!("-X {name}"));
        }
        lines
    }

    /// Only servers reach the registry, and containers reach no server's address. Before
    /// Docker's DNAT, so a published port is caught too.
    fn servers_rules(&self, private: Option<&str>) -> Vec<String> {
        let all = CONTAINER_RANGE;
        let mut lines = vec![format!(":{SERVERS} - [0:0]")];
        if let Some(private) = private {
            for server in &self.servers {
                lines.push(format!(
                    "-A {SERVERS} -s {server}/32 -i {private} -j RETURN"
                ));
            }
        }
        for server in &self.servers {
            lines.push(format!(
                "-A {SERVERS} -d {server}/32 -p tcp -m tcp --dport {REGISTRY_PORT} -j DROP"
            ));
            lines.push(format!(
                "-A {SERVERS} -s {all} -d {server}/32 -m conntrack ! --ctstate RELATED,ESTABLISHED -j DROP"
            ));
        }
        lines
    }

    /// The project chains in `iptables -S`'s listing that no project here has any more.
    pub(in crate::network) fn stale(&self, listed: &str) -> Vec<String> {
        let wanted = self.projects();
        listed
            .lines()
            .filter_map(|line| line.strip_prefix("-N "))
            .map(str::trim)
            .filter(|name| {
                let project = name
                    .strip_prefix(ARRIVAL_PREFIX)
                    .map(|hex| format!("{PROJECT_PREFIX}{hex}"));
                match project {
                    Some(project) => !wanted.contains_key(&project),
                    None => name.starts_with(PROJECT_PREFIX) && !wanted.contains_key(*name),
                }
            })
            .filter(|name| name.chars().all(|c| c.is_ascii_alphanumeric() || c == '-'))
            .map(str::to_owned)
            .collect()
    }

    /// Each project with a container here, by chain: who of it is here, and everyone of it.
    fn projects(&self) -> BTreeMap<String, (BTreeSet<Ipv4Addr>, BTreeSet<Ipv4Addr>)> {
        let mut projects: BTreeMap<String, (BTreeSet<Ipv4Addr>, BTreeSet<Ipv4Addr>)> =
            BTreeMap::new();
        for (&address, &project) in &self.local {
            let (here, everyone) = projects.entry(chain(project)).or_insert_with(|| {
                let elsewhere = self.remote.get(&project).cloned().unwrap_or_default();
                (BTreeSet::new(), elsewhere)
            });
            here.insert(address);
            everyone.insert(address);
        }
        projects
    }
}

// The half of the id that is all chance: iptables takes a name of 28 characters.
fn chain(project: Uuid) -> String {
    format!("{PROJECT_PREFIX}{:016x}", project.as_u64_pair().1)
}

fn arrival(project: &str) -> String {
    let hex = project.strip_prefix(PROJECT_PREFIX).unwrap_or(project);
    format!("{ARRIVAL_PREFIX}{hex}")
}

/// No masquerade to other nodes' containers, which check the sender's own address.
fn keep_rules(private: Option<&str>, others: &[String]) -> Vec<String> {
    let all = CONTAINER_RANGE;
    let mut lines = vec!["*nat".to_owned(), format!(":{KEEP} - [0:0]")];
    if let Some(private) = private {
        for subnet in others {
            lines.push(format!(
                "-A {KEEP} -s {all} -d {subnet} -o {private} -j ACCEPT"
            ));
        }
    }
    lines.push("COMMIT".to_owned());
    lines
}

// Written out again from its parts, so nothing but a range reaches a rule.
fn range(subnet: &str) -> Option<String> {
    let (network, length) = subnet.split_once('/')?;
    let network: Ipv4Addr = network.parse().ok()?;
    let length: u8 = length.parse().ok().filter(|length| *length <= 32)?;
    Some(format!("{network}/{length}"))
}
