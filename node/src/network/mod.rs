#[cfg(target_os = "linux")]
mod firewall;
#[cfg(target_os = "linux")]
mod mesh;

use std::collections::BTreeMap;
use std::fmt;
use std::net::IpAddr;

use meridian_proto::node::mesh::WireGuard;
use tokio_util::sync::CancellationToken;

#[cfg(target_os = "linux")]
pub use self::firewall::FirewallError;
#[cfg(target_os = "linux")]
pub use self::mesh::MeshError;

#[cfg(target_os = "linux")]
pub const INTERFACE: &str = meridian_proto::node::mesh::INTERFACE;
/// Every node's containers, and the servers' own addresses on the mesh.
#[cfg(target_os = "linux")]
pub const CONTAINER_RANGE: &str = meridian_proto::node::mesh::ROUTE;
/// The servers' own addresses on the mesh, where the registry is served.
#[cfg(target_os = "linux")]
pub const MESH_RANGE: &str = meridian_proto::node::mesh::RANGE;
// Matched by interface, not address: a privileged build can forge its source.
#[cfg(target_os = "linux")]
pub const BUILD_BRIDGE: &str = "meridian-build";

#[derive(Debug, thiserror::Error)]
pub enum NetworkError {
    #[cfg(not(target_os = "linux"))]
    #[error("Meridian's firewall needs Linux")]
    NeedsLinux,
    #[cfg(target_os = "linux")]
    #[error(transparent)]
    Firewall(#[from] FirewallError),
    #[cfg(target_os = "linux")]
    #[error(transparent)]
    Mesh(#[from] MeshError),
}

pub struct Firewall {
    shutdown: CancellationToken,
}

impl fmt::Debug for Firewall {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Firewall").finish_non_exhaustive()
    }
}

impl Firewall {
    pub fn new(shutdown: CancellationToken) -> Self {
        Self { shutdown }
    }

    #[cfg(target_os = "linux")]
    pub async fn apply(&self, dns_bridge: Option<&str>) -> Result<(), NetworkError> {
        mesh::ensure_rules(&self.shutdown).await?;
        firewall::ensure_rules(dns_bridge, &self.shutdown).await?;
        Ok(())
    }

    #[cfg(not(target_os = "linux"))]
    #[expect(
        clippy::unused_async,
        clippy::unused_async_trait_impl,
        reason = "the same signature as Linux's, which awaits iptables"
    )]
    pub async fn apply(&self, dns_bridge: Option<&str>) -> Result<(), NetworkError> {
        let _ = (dns_bridge, &self.shutdown);
        Err(NetworkError::NeedsLinux)
    }

    /// `meridian0`'s address, route and peers; `previous` is what was last applied in full.
    #[cfg(target_os = "linux")]
    pub async fn join_mesh(
        &self,
        wireguard: &WireGuard,
        previous: Option<&WireGuard>,
    ) -> Result<(), NetworkError> {
        Ok(mesh::apply(wireguard, previous, &self.shutdown).await?)
    }

    #[cfg(not(target_os = "linux"))]
    #[expect(
        clippy::unused_async,
        clippy::unused_async_trait_impl,
        reason = "the same signature as Linux's, which awaits ip and wg"
    )]
    pub async fn join_mesh(
        &self,
        wireguard: &WireGuard,
        previous: Option<&WireGuard>,
    ) -> Result<(), NetworkError> {
        let _ = (wireguard, previous, &self.shutdown);
        Err(NetworkError::NeedsLinux)
    }

    /// The public address each mesh peer's handshakes last came from, by key.
    #[cfg(target_os = "linux")]
    pub async fn peers_from(&self) -> Result<BTreeMap<String, IpAddr>, NetworkError> {
        Ok(mesh::peers_from(&self.shutdown).await?)
    }

    #[cfg(not(target_os = "linux"))]
    #[expect(
        clippy::unused_async,
        clippy::unused_async_trait_impl,
        reason = "the same signature as Linux's, which awaits wg"
    )]
    pub async fn peers_from(&self) -> Result<BTreeMap<String, IpAddr>, NetworkError> {
        let _ = &self.shutdown;
        Err(NetworkError::NeedsLinux)
    }
}
