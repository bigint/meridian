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
