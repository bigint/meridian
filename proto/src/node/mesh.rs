//! Meridian's own WireGuard network. Every server has `meridian0`, an address in [`RANGE`], and a
//! key it made itself; Meridian tells each one its peers. A node's containers are reached through
//! the peer that holds its subnet, so no other network carries them.

use std::fmt;
use std::net::{IpAddr, Ipv4Addr, SocketAddr};

use base64::Engine as _;
use serde::{Deserialize, Serialize};

pub const INTERFACE: &str = "meridian0";
/// UDP. A server with a public address, or this port forwarded to it, is one others dial.
pub const PORT: u16 = 51820;
/// Servers' own addresses: the /22 below node 1's subnet, which no node gets.
pub const RANGE: &str = "10.0.0.0/22";
/// [`RANGE`]'s prefix length, which `meridian0`'s address carries.
pub const PREFIX: u8 = 22;
/// What `meridian0` carries: every server and every node's containers. A node's own subnet, on its
/// bridge, and [`RANGE`], on `meridian0` itself, are narrower routes than this one.
pub const ROUTE: &str = "10.0.0.0/8";
/// Under the 1500 of most links, less WireGuard's 80 bytes over IPv6.
pub const MTU: u16 = 1420;
/// A host in [`RANGE`]: 10.0.0.1 to 10.0.3.254.
pub const MAX_INDEX: i64 = 1022;
/// A server behind NAT keeps its mapping open, and a relayed peer keeps its path.
pub const KEEPALIVE_SECONDS: u16 = 25;

/// The `index`th server's address, from 1.
pub fn address(index: i64) -> Option<Ipv4Addr> {
    if !(1..=MAX_INDEX).contains(&index) {
        return None;
    }
    let index = u32::try_from(index).ok()?;
    Some(Ipv4Addr::from(
        u32::from(Ipv4Addr::new(10, 0, 0, 0)) + index,
    ))
}

/// A WireGuard public key: 32 bytes, in standard base64.
pub fn key(text: &str) -> Option<String> {
    let text = text.trim();
    let bytes = base64::engine::general_purpose::STANDARD
        .decode(text)
        .ok()?;
    (bytes.len() == 32).then(|| text.to_owned())
}

/// `host:port` another server can dial: an IP address, or a DNS name.
pub fn endpoint(text: &str) -> Option<String> {
    let text = text.trim();
    if let Ok(addr) = text.parse::<SocketAddr>() {
        return (addr.port() != 0 && !addr.ip().is_unspecified()).then(|| addr.to_string());
    }
    let (host, port) = text.rsplit_once(':')?;
    let port: u16 = port.parse().ok().filter(|p| *p != 0)?;
    let label = |l: &str| {
        (1..=63).contains(&l.len())
            && !l.starts_with('-')
            && !l.ends_with('-')
            && l.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'-')
    };
    let host = host.to_ascii_lowercase();
    (host.len() <= 253 && host.contains('.') && host.split('.').all(label))
        .then(|| format!("{host}:{port}"))
}

/// A private IPv4 address a server on the same network dials.
pub fn lan(text: &str) -> Option<Ipv4Addr> {
    let ip = text.trim().parse::<Ipv4Addr>().ok()?;
    (ip.is_private() && !in_containers(ip)).then_some(ip)
}

/// Meridian's own range, which no server's LAN may use.
fn in_containers(ip: Ipv4Addr) -> bool {
    ip.octets()[0] == 10
}

/// Whether a server's own interface address is one the internet reaches.
pub fn is_public(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V4(ip) => {
            let [a, b, ..] = ip.octets();
            !(ip.is_private()
                || ip.is_loopback()
                || ip.is_link_local()
                || ip.is_unspecified()
                || ip.is_broadcast()
                || ip.is_documentation()
                || ip.is_multicast()
                || (a == 100 && (64..128).contains(&b))
                || a == 0
                || a >= 240)
        }
        IpAddr::V6(_) => false,
    }
}

/// What a server says of itself as it joins, and on every install after.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Identity {
    /// Its WireGuard public key.
    pub key: String,
    /// Where others dial it: its public address, or a forwarded port. None behind NAT.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub endpoint: Option<String>,
    /// Its address on its own network, for servers behind the same NAT.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub lan: Option<String>,
}

/// This server's place in the mesh, as Meridian has it.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct WireGuard {
    pub address: Option<Ipv4Addr>,
    /// Sorted by key.
    pub peers: Vec<Peer>,
}

#[derive(Clone, PartialEq, Eq, PartialOrd, Ord, Serialize, Deserialize)]
pub struct Peer {
    pub key: String,
    /// None for a peer that dials this server.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub endpoint: Option<String>,
    /// Its own address and subnet, and those of the servers it relays to this one; sorted.
    pub allowed: Vec<String>,
}

impl fmt::Debug for Peer {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Peer")
            .field("key", &self.key)
            .field("endpoint", &self.endpoint)
            .field("allowed", &self.allowed)
            .finish()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn addresses_fill_the_range() {
        assert_eq!(address(0), None);
        assert_eq!(address(1), Some(Ipv4Addr::new(10, 0, 0, 1)));
        assert_eq!(address(255), Some(Ipv4Addr::new(10, 0, 0, 255)));
        assert_eq!(address(256), Some(Ipv4Addr::new(10, 0, 1, 0)));
        assert_eq!(address(MAX_INDEX), Some(Ipv4Addr::new(10, 0, 3, 254)));
        assert_eq!(address(MAX_INDEX + 1), None);
    }

    #[test]
    fn keys_are_32_bytes() {
        assert!(key("yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=").is_some());
        assert!(key("yAnz5TF+lXXJte14tji3zlMNq+hd2rYU").is_none());
        assert!(key("not base64!").is_none());
    }

    #[test]
    fn endpoints() {
        assert_eq!(
            endpoint("51.68.212.117:51820").as_deref(),
            Some("51.68.212.117:51820")
        );
        assert_eq!(
            endpoint("Edge.Example.com:51820").as_deref(),
            Some("edge.example.com:51820")
        );
        assert_eq!(endpoint("0.0.0.0:51820"), None);
        assert_eq!(endpoint("1.2.3.4:0"), None);
        assert_eq!(endpoint("localhost:51820"), None);
        assert_eq!(endpoint("1.2.3.4"), None);
    }

    #[test]
    fn lan_is_private_and_off_meridian() {
        assert_eq!(lan("192.168.0.172"), Some(Ipv4Addr::new(192, 168, 0, 172)));
        assert_eq!(lan("10.0.4.1"), None);
        assert_eq!(lan("51.68.212.117"), None);
    }

    #[test]
    fn public() {
        assert!(is_public("51.68.212.117".parse().unwrap()));
        assert!(!is_public("192.168.0.1".parse().unwrap()));
        assert!(!is_public("100.100.1.1".parse().unwrap()));
        assert!(!is_public("10.0.0.1".parse().unwrap()));
    }
}
