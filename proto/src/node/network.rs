//! Servers reach one another over the operator's own WireGuard network, such as Tailscale or
//! NetBird. Each node's containers get a subnet of [`CONTAINER_RANGE`], routed to that node.

use std::net::Ipv4Addr;

use serde::{Deserialize, Serialize};

pub const CONTAINER_RANGE: &str = "10.0.0.0/8";
/// Under any tunnel's overhead.
pub const MTU: u16 = 1280;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Identity {
    /// SHA-256 hex of a secret only this machine keeps.
    pub key: String,
    /// None for a server that runs alone.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub private_address: Option<Ipv4Addr>,
}

pub fn key(text: &str) -> Option<String> {
    let text = text.trim().to_ascii_lowercase();
    (text.len() == 64 && text.bytes().all(|b| b.is_ascii_hexdigit())).then_some(text)
}

/// One a host can hold, outside the containers' range.
pub fn private_address(ip: Ipv4Addr) -> Option<Ipv4Addr> {
    let usable = !(ip.is_loopback()
        || ip.is_unspecified()
        || ip.is_broadcast()
        || ip.is_multicast()
        || ip.is_link_local()
        || ip.is_documentation()
        || ip.octets()[0] == 0
        || ip.octets()[0] == 10);
    usable.then_some(ip)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_key_is_64_hex_digits() {
        let key64 = "a".repeat(64);
        assert_eq!(key(&key64), Some(key64.clone()));
        assert_eq!(key(&"A".repeat(64)), Some(key64));
        assert_eq!(key(&"a".repeat(63)), None);
        assert_eq!(key(&"g".repeat(64)), None);
    }

    #[test]
    fn a_private_address_is_one_a_host_holds() {
        for ok in ["100.101.102.103", "192.168.1.5", "172.31.4.5"] {
            let ip: Ipv4Addr = ok.parse().unwrap();
            assert_eq!(private_address(ip), Some(ip), "{ok}");
        }
        for bad in [
            "127.0.0.1",
            "0.0.0.0",
            "169.254.1.1",
            "224.0.0.1",
            "255.255.255.255",
            "10.1.2.3",
        ] {
            assert_eq!(private_address(bad.parse().unwrap()), None, "{bad}");
        }
    }
}
