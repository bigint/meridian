//! The kernel's WireGuard, configured through its generic netlink family as
//! `wg setconf` does: the key, the port and every peer in one message that
//! replaces the peers the device had.

use futures_util::StreamExt as _;
use genetlink::GenetlinkError;
use netlink_packet_core::{DecodeError, NLM_F_ACK, NLM_F_REQUEST, NetlinkMessage, NetlinkPayload};
use netlink_packet_generic::GenlMessage;
use netlink_packet_wireguard::{
    WireguardAddressFamily, WireguardAllowedIp, WireguardAllowedIpAttr, WireguardAttribute,
    WireguardCmd, WireguardDeviceFlags, WireguardMessage, WireguardPeer, WireguardPeerAttribute,
    WireguardPeerFlags,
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

/// Gives `wg0` the key, port and peers in `wanted`.
pub(super) async fn configure(key: &PrivateKey, wanted: &Wanted) -> Result<(), KernelError> {
    let (connection, mut handle, _) = genetlink::new_connection().map_err(KernelError::Socket)?;
    let connection = tokio::spawn(connection);
    let result = async {
        let mut request = NetlinkMessage::from(GenlMessage::from_payload(device(key, wanted)));
        request.header.flags = NLM_F_REQUEST | NLM_F_ACK;
        let mut answers = handle
            .request(request)
            .await
            .map_err(KernelError::Request)?;
        while let Some(answer) = answers.next().await {
            if let NetlinkPayload::Error(err) = answer.map_err(KernelError::Decode)?.payload
                && err.code.is_some()
            {
                return Err(KernelError::Refused(err.to_io()));
            }
        }
        Ok(())
    }
    .await;
    connection.abort();
    result
}

fn device(key: &PrivateKey, wanted: &Wanted) -> WireguardMessage {
    WireguardMessage {
        cmd: WireguardCmd::SetDevice,
        attributes: vec![
            WireguardAttribute::IfName(INTERFACE.to_owned()),
            WireguardAttribute::PrivateKey(key.to_bytes()),
            WireguardAttribute::ListenPort(wanted.listen_port),
            WireguardAttribute::Flags(WireguardDeviceFlags::ReplacePeers),
            WireguardAttribute::Peers(wanted.peers.iter().map(peer).collect()),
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
