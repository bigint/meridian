//! What `wg0` should be, read from Meridian's mesh and checked before
//! anything on the server changes. A malformed address changes nothing; a
//! malformed peer is left out, so the other servers stay reachable.

use std::fmt;
use std::io;
use std::net::SocketAddr;
use std::time::Duration;

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use ipnet::IpNet;
use meridian_proto::node;

use super::ApplyError;

/// Holds NAT mappings open between servers behind NAT.
pub(super) const KEEPALIVE_SECS: u16 = 25;
/// How long resolving one peer's endpoint may take.
const RESOLVE_TIMEOUT: Duration = Duration::from_secs(10);

/// `wg0` as Meridian wants it.
#[derive(Debug)]
pub(super) struct Wanted {
    /// This server's mesh address with the mesh's prefix.
    pub address: IpNet,
    pub listen_port: u16,
    /// Every peer that resolved: the device's whole set, so one Meridian no
    /// longer lists is dropped.
    pub peers: Vec<Peer>,
    /// The peers' container subnets, routed through `wg0`. A peer's own
    /// `/32` needs no route: `wg0`'s `/16` address covers it.
    pub routes: Vec<IpNet>,
}

/// Another server, as WireGuard takes it.
#[derive(Clone, PartialEq, Eq)]
pub(super) struct Peer {
    pub public_key: [u8; 32],
    /// Mixed into every handshake with this peer; none when Meridian sent
    /// none.
    pub preshared_key: Option<[u8; 32]>,
    pub endpoint: Option<SocketAddr>,
    /// Masked to their prefix, as WireGuard keeps them.
    pub allowed_ips: Vec<IpNet>,
}

/// Leaves the preshared key out.
impl fmt::Debug for Peer {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Peer")
            .field("public_key", &STANDARD.encode(self.public_key))
            .field("preshared_key", &self.preshared_key.map(|_| "<redacted>"))
            .field("endpoint", &self.endpoint)
            .field("allowed_ips", &self.allowed_ips)
            .finish()
    }
}

impl Wanted {
    /// Checks `mesh` and resolves the peers' endpoints. A peer that is
    /// malformed or whose endpoint doesn't resolve is logged and left out:
    /// one bad server mustn't cut this one off from the rest.
    pub(super) async fn resolve(mesh: &node::Mesh) -> Result<Self, ApplyError> {
        let address: IpNet = mesh.address.parse().map_err(|source| ApplyError::Address {
            address: mesh.address.clone(),
            source,
        })?;
        let mut peers: Vec<Peer> = Vec::with_capacity(mesh.peers.len());
        for peer in &mesh.peers {
            match Peer::resolve(peer).await {
                Ok(peer) if peers.iter().any(|p| p.public_key == peer.public_key) => {
                    tracing::warn!(
                        "mesh: peer {} listed twice; the first kept",
                        STANDARD.encode(peer.public_key)
                    );
                }
                Ok(peer) => peers.push(peer),
                Err(err) => {
                    tracing::warn!("mesh: left out {}", meridian_proto::runtime::report(&err));
                }
            }
        }
        let routes = peers
            .iter()
            .flat_map(|peer| &peer.allowed_ips)
            .filter(|net| net.prefix_len() < net.max_prefix_len())
            .copied()
            .collect();
        Ok(Self {
            address,
            listen_port: mesh.listen_port,
            peers,
            routes,
        })
    }
}

impl Peer {
    async fn resolve(peer: &node::Peer) -> Result<Self, ApplyError> {
        let name = || peer.public_key.clone();
        let public_key = STANDARD
            .decode(peer.public_key.trim())
            .ok()
            .and_then(|key| <[u8; 32]>::try_from(key).ok())
            .ok_or_else(|| ApplyError::PeerKey { peer: name() })?;
        let preshared_key = if peer.preshared_key.is_empty() {
            None
        } else {
            Some(
                STANDARD
                    .decode(peer.preshared_key.trim())
                    .ok()
                    .and_then(|key| <[u8; 32]>::try_from(key).ok())
                    .ok_or_else(|| ApplyError::PresharedKey { peer: name() })?,
            )
        };
        let endpoint = if peer.endpoint.is_empty() {
            None
        } else {
            let failed = |source| ApplyError::Endpoint {
                peer: name(),
                endpoint: peer.endpoint.clone(),
                source,
            };
            let lookup = tokio::net::lookup_host(peer.endpoint.as_str());
            let mut found = tokio::time::timeout(RESOLVE_TIMEOUT, lookup)
                .await
                .map_err(|_| failed(io::Error::new(io::ErrorKind::TimedOut, "no answer")))?
                .map_err(failed)?;
            Some(
                found
                    .next()
                    .ok_or_else(|| failed(io::Error::new(io::ErrorKind::NotFound, "no address")))?,
            )
        };
        let allowed_ips = peer
            .allowed_ips
            .iter()
            .map(|cidr| {
                cidr.parse::<IpNet>()
                    .map(|net| net.trunc())
                    .map_err(|source| ApplyError::AllowedIp {
                        peer: name(),
                        cidr: cidr.clone(),
                        source,
                    })
            })
            .collect::<Result<_, _>>()?;
        Ok(Self {
            public_key,
            preshared_key,
            endpoint,
            allowed_ips,
        })
    }
}
