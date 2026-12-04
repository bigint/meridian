//! The kernel's WireGuard, configured through its generic netlink family:
//! the key, the port and every wanted peer updated in place, and only the
//! peers Meridian no longer lists removed, so the sessions of the rest
//! survive a reapply.

use std::collections::HashSet;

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

/// Gives `wg0` the key, port and peers in `wanted`, and removes the peers
/// it has that `wanted` doesn't list.
pub(super) async fn configure(key: &PrivateKey, wanted: &Wanted) -> Result<(), KernelError> {
    let (connection, mut handle, _) = genetlink::new_connection().map_err(KernelError::Socket)?;
    let connection = tokio::spawn(connection);
    let result = async {
        let have = peer_keys(&mut handle).await?;
        let set = device(key, wanted, &have);
        request(&mut handle, set, NLM_F_REQUEST | NLM_F_ACK).await?;
        Ok(())
    }
    .await;
    connection.abort();
    result
}

/// The public keys of the peers `wg0` has now.
async fn peer_keys(handle: &mut GenetlinkHandle) -> Result<HashSet<[u8; 32]>, KernelError> {
    let get = WireguardMessage {
        cmd: WireguardCmd::GetDevice,
        attributes: vec![WireguardAttribute::IfName(INTERFACE.to_owned())],
    };
    // A device with many peers comes in several messages.
    let answers = request(handle, get, NLM_F_REQUEST | NLM_F_DUMP).await?;
    let mut keys = HashSet::new();
    for answer in answers {
        for attribute in answer.attributes {
            let WireguardAttribute::Peers(peers) = attribute else {
                continue;
            };
            for WireguardPeer(attributes) in peers {
                keys.extend(
                    attributes
                        .into_iter()
                        .find_map(|attribute| match attribute {
                            WireguardPeerAttribute::PublicKey(key) => Some(key),
                            _ => None,
                        }),
                );
            }
        }
    }
    Ok(keys)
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
fn device(key: &PrivateKey, wanted: &Wanted, have: &HashSet<[u8; 32]>) -> WireguardMessage {
    let listed: HashSet<[u8; 32]> = wanted.peers.iter().map(|p| p.public_key).collect();
    let mut peers: Vec<WireguardPeer> = wanted.peers.iter().map(peer).collect();
    peers.extend(have.difference(&listed).map(|key| {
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

fn peer(peer: &Peer) -> WireguardPeer {
    let mut attributes = vec![
        WireguardPeerAttribute::PublicKey(peer.public_key),
        WireguardPeerAttribute::PersistentKeepalive(KEEPALIVE_SECS),
        WireguardPeerAttribute::Flags(WireguardPeerFlags::ReplaceAllowedIps),
    ];
    // Always set, so a key Meridian stopped sending is cleared to zero.
    attributes.push(WireguardPeerAttribute::PresharedKey(
        peer.preshared_key.unwrap_or_default(),
    ));
    if let Some(endpoint) = peer.endpoint {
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
