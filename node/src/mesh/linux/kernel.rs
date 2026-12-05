//! The kernel's WireGuard, configured through its generic netlink family:
//! the key, the port and every wanted peer updated in place, and only the
//! peers Meridian no longer lists removed, so the sessions of the rest
//! survive a reapply. A peer with a live session keeps the endpoint
//! WireGuard learned from it, so one behind NAT stays reachable where it
//! roamed to.

use std::collections::{HashMap, HashSet};
use std::net::SocketAddr;
use std::time::{Duration, SystemTime};

use futures_util::StreamExt as _;
use genetlink::{GenetlinkError, GenetlinkHandle};
use netlink_packet_core::{
    DecodeError, NLM_F_ACK, NLM_F_DUMP, NLM_F_REQUEST, NetlinkMessage, NetlinkPayload,
};
use netlink_packet_generic::GenlMessage;
use netlink_packet_wireguard::{
    WireguardAddressFamily, WireguardAllowedIp, WireguardAllowedIpAttr, WireguardAttribute,
    WireguardCmd, WireguardMessage, WireguardPeer, WireguardPeerAttribute, WireguardPeerFlags,
};

use super::plan::{KEEPALIVE_SECS, Peer, Wanted};
use crate::mesh::INTERFACE;
use crate::mesh::key::PrivateKey;

/// The kernel didn't take the configuration.
#[derive(Debug, thiserror::Error)]
pub enum KernelError {
    #[error("opening generic netlink")]
    Socket(#[source] std::io::Error),
    #[error("asking the kernel")]
    Request(#[source] GenetlinkError),
    #[error("reading the kernel's answer")]
    Decode(#[source] DecodeError),
    #[error("the kernel refused it")]
    Refused(#[source] std::io::Error),
}

/// How long after its last handshake a peer's session is dead: WireGuard
/// rejects a session's keys three minutes after the handshake that made
/// them, and a live one, kept busy by the keepalive, makes new ones every
/// two.
const SESSION_LIFETIME: Duration = Duration::from_secs(180);

/// Gives `wg0` the key, port and peers in `wanted`, and removes the peers
/// it has that `wanted` doesn't list.
pub(super) async fn configure(key: &PrivateKey, wanted: &Wanted) -> Result<(), KernelError> {
    let (connection, mut handle, _) = genetlink::new_connection().map_err(KernelError::Socket)?;
    let connection = tokio::spawn(connection);
    let result = async {
        let have = peers(&mut handle).await?;
        let set = device(key, wanted, &have);
        request(&mut handle, set, NLM_F_REQUEST | NLM_F_ACK).await?;
        Ok(())
    }
    .await;
    connection.abort();
    result
}

/// The peers `wg0` has now, by public key: whether each has a live
/// session at an endpoint, one it may have roamed to.
async fn peers(handle: &mut GenetlinkHandle) -> Result<HashMap<[u8; 32], bool>, KernelError> {
    let get = WireguardMessage {
        cmd: WireguardCmd::GetDevice,
        attributes: vec![WireguardAttribute::IfName(INTERFACE.to_owned())],
    };
    // A device with many peers comes in several messages.
    let answers = request(handle, get, NLM_F_REQUEST | NLM_F_DUMP).await?;
    let now = SystemTime::now();
    let mut peers = HashMap::new();
    for answer in answers {
        for attribute in answer.attributes {
            let WireguardAttribute::Peers(listed) = attribute else {
                continue;
            };
            for WireguardPeer(attributes) in listed {
                let (mut key, mut endpoint, mut handshake) = (None, None, 0);
                for attribute in attributes {
                    match attribute {
                        WireguardPeerAttribute::PublicKey(k) => key = Some(k),
                        WireguardPeerAttribute::Endpoint(e) => endpoint = Some(e),
                        WireguardPeerAttribute::LastHandshake(t) => handshake = t.seconds,
                        _ => {}
                    }
                }
                if let Some(key) = key {
                    peers.insert(key, live(endpoint, handshake, now));
                }
            }
        }
    }
    Ok(peers)
}

/// Whether a peer at `endpoint` whose last handshake was `handshake`
/// seconds past the epoch (zero for none yet) has a live session at `now`.
fn live(endpoint: Option<SocketAddr>, handshake: i64, now: SystemTime) -> bool {
    let Ok(seconds @ 1..) = u64::try_from(handshake) else {
        return false;
    };
    let at = SystemTime::UNIX_EPOCH + Duration::from_secs(seconds);
    // A handshake ahead of the clock, which stepped back, counts as now.
    endpoint.is_some() && now.duration_since(at).unwrap_or_default() < SESSION_LIFETIME
}

/// Sends `message` with `flags` and gathers the kernel's answers, failing
/// on the first error it reports.
async fn request(
    handle: &mut GenetlinkHandle,
    message: WireguardMessage,
    flags: u16,
) -> Result<Vec<WireguardMessage>, KernelError> {
    let mut request = NetlinkMessage::from(GenlMessage::from_payload(message));
    request.header.flags = flags;
    let mut answers = handle
        .request(request)
        .await
        .map_err(KernelError::Request)?;
    let mut messages = Vec::new();
    while let Some(answer) = answers.next().await {
        match answer.map_err(KernelError::Decode)?.payload {
            NetlinkPayload::Error(err) if err.code.is_some() => {
                return Err(KernelError::Refused(err.to_io()));
            }
            NetlinkPayload::InnerMessage(message) => messages.push(message.payload),
            _ => {}
        }
    }
    Ok(messages)
}

/// One `SetDevice` without `ReplacePeers`: each wanted peer is updated in
/// place (the kernel keeps its session), and each of `have` that isn't
/// wanted is removed.
fn device(key: &PrivateKey, wanted: &Wanted, have: &HashMap<[u8; 32], bool>) -> WireguardMessage {
    let listed: HashSet<[u8; 32]> = wanted.peers.iter().map(|p| p.public_key).collect();
    let mut peers: Vec<WireguardPeer> = wanted
        .peers
        .iter()
        .map(|p| peer(p, have.get(&p.public_key).copied().unwrap_or(false)))
        .collect();
    peers.extend(have.keys().filter(|key| !listed.contains(*key)).map(|key| {
        WireguardPeer(vec![
            WireguardPeerAttribute::PublicKey(*key),
            WireguardPeerAttribute::Flags(WireguardPeerFlags::RemoveMe),
        ])
    }));
    WireguardMessage {
        cmd: WireguardCmd::SetDevice,
        attributes: vec![
            WireguardAttribute::IfName(INTERFACE.to_owned()),
            WireguardAttribute::PrivateKey(key.to_bytes()),
            WireguardAttribute::ListenPort(wanted.listen_port),
            WireguardAttribute::Peers(peers),
        ],
    }
}

/// `peer` as the kernel takes it. Its endpoint from Meridian is set only
/// when the peer has no `live` session: a peer that is new, has none yet or
/// went quiet. A live session's endpoint is where the peer's last
/// authenticated packet came from, which WireGuard follows as the peer
/// roams; resetting it every pass would send a peer behind NAT, whose
/// router forwards Meridian's port elsewhere or not at all, to an address
/// that doesn't reach it until it next speaks.
fn peer(peer: &Peer, live: bool) -> WireguardPeer {
    let mut attributes = vec![
        WireguardPeerAttribute::PublicKey(peer.public_key),
        WireguardPeerAttribute::PersistentKeepalive(KEEPALIVE_SECS),
        WireguardPeerAttribute::Flags(WireguardPeerFlags::ReplaceAllowedIps),
    ];
    // Always set, so a key Meridian stopped sending is cleared to zero.
    attributes.push(WireguardPeerAttribute::PresharedKey(
        peer.preshared_key.unwrap_or_default(),
    ));
    if let Some(endpoint) = peer.endpoint.filter(|_| !live) {
        attributes.push(WireguardPeerAttribute::Endpoint(endpoint));
    }
    let allowed = peer
        .allowed_ips
        .iter()
        .map(|net| {
            let family = if net.addr().is_ipv4() {
                WireguardAddressFamily::Ipv4
            } else {
                WireguardAddressFamily::Ipv6
            };
            WireguardAllowedIp(vec![
                WireguardAllowedIpAttr::Family(family),
                WireguardAllowedIpAttr::IpAddr(net.addr()),
                WireguardAllowedIpAttr::Cidr(net.prefix_len()),
            ])
        })
        .collect();
    attributes.push(WireguardPeerAttribute::AllowedIps(allowed));
    WireguardPeer(attributes)
}
