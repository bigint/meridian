//! Who each server's WireGuard peers are, and how it reaches them. Servers on one network dial
//! each other on their LAN addresses; servers with an endpoint are dialled; any other two reach
//! each other through the first live server with an endpoint, which forwards between its peers.
//!
//! Two servers are on one network when both come from one public address, behind one NAT, or
//! Meridian sees each come from its own LAN address, with no NAT between it and Meridian. A server's
//! public address is the one Meridian sees its reports from or, when those come over a private
//! network or a VPN, the one a server with an endpoint sees its WireGuard handshakes from.

use std::collections::BTreeMap;
use std::net::{IpAddr, Ipv4Addr};
use uuid::Uuid;

use meridian_proto::node::mesh::{self, Peer, WireGuard};

use crate::join;
use crate::servers::Server;

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Member<'a> {
    pub id: Uuid,
    pub address: Ipv4Addr,
    pub key: &'a str,
    pub endpoint: Option<&'a str>,
    pub lan: Option<Ipv4Addr>,
    /// Where its reports come from: one address for servers behind one NAT.
    pub seen: Option<IpAddr>,
    /// Where its handshakes come from, as a server with an endpoint sees them.
    pub nat: Option<IpAddr>,
    pub subnet: Option<String>,
    /// Whether its agent or its node was heard lately: only a live server relays, while one is.
    pub live: bool,
}

impl<'a> Member<'a> {
    /// None for a deleted server, or one whose installer hasn't put it on the mesh yet.
    pub fn of(server: &'a Server, live: bool) -> Option<Self> {
        if server.deleted_at.is_some() {
            return None;
        }
        Some(Self {
            id: server.id,
            address: server.mesh_address()?,
            key: server.wg_key.as_deref()?,
            endpoint: server.endpoint.as_deref(),
            lan: server.lan_address.as_deref().and_then(mesh::lan),
            seen: server.public_ip.as_deref().and_then(|ip| ip.parse().ok()),
            nat: server.nat_ip.as_deref().and_then(|ip| ip.parse().ok()),
            subnet: server.node_index.map(join::subnet),
            live,
        })
    }

    /// What reaches it: its own address, and its containers.
    fn owns(&self) -> impl Iterator<Item = String> + '_ {
        std::iter::once(format!("{}/32", self.address)).chain(self.subnet.clone())
    }

    fn on_one_network_with(&self, other: &Self) -> bool {
        let behind_one_nat = self.public().is_some() && self.public() == other.public();
        behind_one_nat || (self.seen_at_lan() && other.seen_at_lan())
    }

    /// The public address it reaches the internet from, if anyone saw one.
    fn public(&self) -> Option<IpAddr> {
        self.seen
            .filter(|ip| mesh::is_public(*ip))
            .or(self.nat.filter(|ip| mesh::is_public(*ip)))
    }

    fn seen_at_lan(&self) -> bool {
        self.lan
            .is_some_and(|lan| self.seen == Some(IpAddr::V4(lan)))
    }
}

/// `me`'s address and peers; None while `me` isn't on the mesh.
pub fn wireguard(me: Uuid, members: &[Member<'_>]) -> Option<WireGuard> {
    let this = members.iter().find(|m| m.id == me)?;
    let mut sorted: Vec<&Member<'_>> = members.iter().collect();
    sorted.sort_by_key(|m| m.address);
    // Any server with an endpoint forwards; the first live one does, so every server picks the
    // same. With none live, the first with an endpoint still does, so a quiet Meridian cuts no one off.
    let dialled = || sorted.iter().filter(|m| m.endpoint.is_some() && m.id != me);
    let relay = dialled()
        .find(|m| m.live)
        .or_else(|| dialled().next())
        .copied();
    // Peer key → (endpoint, allowed).
    let mut peers: BTreeMap<&str, (Option<String>, Vec<String>)> = BTreeMap::new();
    let mut relayed = Vec::new();
    for other in sorted.iter().filter(|m| m.id != me) {
        // Both need a LAN address, or one would dial the other directly while that one went
        // through the relay, and each would drop what the other sent.
        let endpoint = if this.on_one_network_with(other)
            && this.lan.is_some()
            && let Some(lan) = other.lan
        {
            Some(Some(format!("{lan}:{}", mesh::PORT)))
        } else if let Some(endpoint) = other.endpoint {
            Some(Some(endpoint.to_owned()))
        } else if this.endpoint.is_some() {
            // It dials this one.
            Some(None)
        } else {
            None
        };
        match endpoint {
            Some(endpoint) => {
                peers.entry(other.key).or_default().0.clone_from(&endpoint);
                peers.entry(other.key).or_default().1.extend(other.owns());
            }
            None => relayed.push(*other),
        }
    }
    if let Some(relay) = relay {
        for other in relayed {
            // The relay's own entry exists: it has an endpoint.
            if let Some(entry) = peers.get_mut(relay.key) {
                entry.1.extend(other.owns());
            }
        }
    }
    Some(WireGuard {
        address: Some(this.address),
        peers: peers
            .into_iter()
            .map(|(key, (endpoint, mut allowed))| {
                allowed.sort();
                allowed.dedup();
                Peer {
                    key: key.to_owned(),
                    endpoint,
                    allowed,
                }
            })
            .collect(),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn member<'a>(
        n: u8,
        key: &'a str,
        endpoint: Option<&'a str>,
        seen: Option<&str>,
        node: Option<i64>,
    ) -> Member<'a> {
        Member {
            id: Uuid::from_u128(u128::from(n)),
            address: Ipv4Addr::new(10, 0, 0, n),
            key,
            endpoint,
            lan: Some(Ipv4Addr::new(192, 168, 0, n)),
            seen: seen.map(|ip| ip.parse().unwrap()),
            nat: None,
            subnet: node.map(join::subnet),
            live: true,
        }
    }

    fn peer(wg: &WireGuard, key: &str) -> Option<Peer> {
        wg.peers.iter().find(|p| p.key == key).cloned()
    }

    #[test]
    fn not_on_the_mesh_gets_nothing() {
        let a = member(1, "a", None, None, None);
        assert_eq!(wireguard(Uuid::from_u128(9), &[a]), None);
    }

    #[test]
    fn public_servers_dial_each_other() {
        let a = member(1, "a", Some("1.1.1.1:51820"), Some("1.1.1.1"), Some(1));
        let b = member(2, "b", Some("2.2.2.2:51820"), Some("2.2.2.2"), Some(2));
        let wg = wireguard(a.id, &[a.clone(), b]).unwrap();
        assert_eq!(wg.address, Some(Ipv4Addr::new(10, 0, 0, 1)));
        assert_eq!(
            peer(&wg, "b").unwrap(),
            Peer {
                key: "b".into(),
                endpoint: Some("2.2.2.2:51820".into()),
                allowed: vec!["10.0.0.2/32".into(), "10.0.8.0/22".into()],
            }
        );
    }

    #[test]
    fn a_server_behind_nat_dials_a_public_one_which_waits() {
        let public = member(1, "p", Some("1.1.1.1:51820"), Some("1.1.1.1"), Some(1));
        let home = member(2, "h", None, Some("9.9.9.9"), Some(2));
        let members = [public.clone(), home.clone()];
        let from_home = wireguard(home.id, &members).unwrap();
        assert_eq!(
            peer(&from_home, "p").unwrap().endpoint.as_deref(),
            Some("1.1.1.1:51820")
        );
        let from_public = wireguard(public.id, &members).unwrap();
        assert_eq!(peer(&from_public, "h").unwrap().endpoint, None);
        assert_eq!(
            peer(&from_public, "h").unwrap().allowed,
            vec!["10.0.0.2/32".to_owned(), "10.0.8.0/22".to_owned()]
        );
    }

    #[test]
    fn servers_behind_one_nat_dial_each_others_lan_address() {
        let control = member(1, "c", None, Some("9.9.9.9"), None);
        let node = member(2, "n", None, Some("9.9.9.9"), Some(1));
        let wg = wireguard(control.id, &[control.clone(), node]).unwrap();
        assert_eq!(
            peer(&wg, "n").unwrap().endpoint.as_deref(),
            Some("192.168.0.2:51820")
        );
    }

    #[test]
    fn the_lan_wins_over_a_forwarded_port_behind_the_same_nat() {
        let a = member(1, "a", None, Some("9.9.9.9"), None);
        let b = member(2, "b", Some("9.9.9.9:51820"), Some("9.9.9.9"), None);
        let wg = wireguard(a.id, &[a.clone(), b]).unwrap();
        assert_eq!(
            peer(&wg, "b").unwrap().endpoint.as_deref(),
            Some("192.168.0.2:51820")
        );
    }

    #[test]
    fn servers_behind_different_nats_go_through_the_first_public_server() {
        let home = member(1, "h", None, Some("9.9.9.9"), Some(1));
        let office = member(2, "o", None, Some("8.8.8.8"), Some(2));
        let relay = member(3, "r", Some("3.3.3.3:51820"), Some("3.3.3.3"), Some(3));
        let later = member(4, "l", Some("4.4.4.4:51820"), Some("4.4.4.4"), None);
        let members = [home.clone(), office.clone(), relay.clone(), later];
        let wg = wireguard(home.id, &members).unwrap();
        assert!(peer(&wg, "o").is_none());
        assert_eq!(
            peer(&wg, "r").unwrap().allowed,
            vec![
                "10.0.0.2/32".to_owned(),
                "10.0.0.3/32".to_owned(),
                "10.0.12.0/22".to_owned(),
                "10.0.8.0/22".to_owned(),
            ]
        );
        assert_eq!(
            peer(&wg, "l").unwrap().allowed,
            vec!["10.0.0.4/32".to_owned()]
        );
        // The relay has both as peers of its own, so it forwards between them.
        let at_relay = wireguard(relay.id, &members).unwrap();
        assert!(peer(&at_relay, "h").is_some());
        assert!(peer(&at_relay, "o").is_some());
    }

    #[test]
    fn with_no_public_server_other_nats_are_out_of_reach() {
        let home = member(1, "h", None, Some("9.9.9.9"), None);
        let office = member(2, "o", None, Some("8.8.8.8"), None);
        let wg = wireguard(home.id, &[home.clone(), office]).unwrap();
        assert_eq!(wg.peers, []);
    }

    #[test]
    fn servers_meridian_sees_at_their_own_lan_address_dial_it() {
        let a = member(1, "a", None, Some("192.168.0.1"), None);
        let b = member(2, "b", None, Some("192.168.0.2"), None);
        let wg = wireguard(a.id, &[a.clone(), b]).unwrap();
        assert_eq!(
            peer(&wg, "b").unwrap().endpoint.as_deref(),
            Some("192.168.0.2:51820")
        );
    }

    #[test]
    fn one_private_address_seen_for_all_is_no_network() {
        // A NAT between them and Meridian hides them all behind its own private address.
        let a = member(1, "a", None, Some("172.16.0.1"), None);
        let b = member(2, "b", None, Some("172.16.0.1"), None);
        let wg = wireguard(a.id, &[a.clone(), b]).unwrap();
        assert_eq!(wg.peers, []);
    }

    #[test]
    fn over_a_vpn_the_address_handshakes_come_from_finds_one_nat() {
        // Each reaches Meridian at its own VPN address, which says nothing of its network.
        let mut control = member(1, "c", None, Some("100.100.1.28"), None);
        let mut node = member(2, "n", None, Some("100.100.1.16"), Some(1));
        let mut away = member(3, "a", None, Some("100.100.1.17"), Some(2));
        let public = member(4, "p", Some("1.1.1.1:51820"), Some("100.100.1.15"), Some(3));
        let lan = |wg: &WireGuard, key: &str| peer(wg, key).and_then(|p| p.endpoint);
        let unseen = [control.clone(), node.clone(), away.clone(), public.clone()];
        assert_eq!(lan(&wireguard(control.id, &unseen).unwrap(), "n"), None);

        control.nat = Some("9.9.9.9".parse().unwrap());
        node.nat = Some("9.9.9.9".parse().unwrap());
        away.nat = Some("8.8.8.8".parse().unwrap());
        let seen = [control.clone(), node, away, public];
        let wg = wireguard(control.id, &seen).unwrap();
        assert_eq!(lan(&wg, "n").as_deref(), Some("192.168.0.2:51820"));
        assert!(peer(&wg, "a").is_none());
        assert_eq!(lan(&wg, "p").as_deref(), Some("1.1.1.1:51820"));
    }

    #[test]
    fn behind_one_nat_without_both_lan_addresses_both_go_through_the_relay() {
        let a = member(1, "a", None, Some("9.9.9.9"), Some(1));
        let mut b = member(2, "b", None, Some("9.9.9.9"), Some(2));
        b.lan = None;
        let relay = member(3, "r", Some("3.3.3.3:51820"), Some("3.3.3.3"), None);
        let members = [a.clone(), b.clone(), relay];
        for (me, other) in [(a.id, "b"), (b.id, "a")] {
            let wg = wireguard(me, &members).unwrap();
            assert!(peer(&wg, other).is_none(), "{other} is direct from {me}");
            let via = peer(&wg, "r").unwrap();
            let theirs = if other == "a" { &a } else { &b };
            assert!(via.allowed.contains(&format!("{}/32", theirs.address)));
        }
    }

    #[test]
    fn a_quiet_server_relays_only_while_no_live_one_can() {
        let home = member(1, "h", None, Some("9.9.9.9"), None);
        let office = member(2, "o", None, Some("8.8.8.8"), None);
        let mut first = member(3, "f", Some("3.3.3.3:51820"), Some("3.3.3.3"), None);
        first.live = false;
        let second = member(4, "s", Some("4.4.4.4:51820"), Some("4.4.4.4"), None);
        let via = |members: &[Member<'_>], key: &str| {
            let wg = wireguard(home.id, members).unwrap();
            peer(&wg, key)
                .unwrap()
                .allowed
                .contains(&"10.0.0.2/32".to_owned())
        };
        let members = [home.clone(), office.clone(), first.clone(), second.clone()];
        assert!(via(&members, "s"));
        assert!(!via(&members, "f"));
        let mut quiet = second;
        quiet.live = false;
        let members = [home.clone(), office, first, quiet];
        assert!(via(&members, "f"));
    }
}
