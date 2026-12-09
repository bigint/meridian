#[cfg(target_os = "linux")]
mod firewall;
mod isolation;
#[cfg(target_os = "linux")]
mod mesh;

use std::collections::BTreeMap;
use std::fmt;
use std::net::{IpAddr, Ipv4Addr};

use meridian_proto::node::mesh::WireGuard;
use std::time::Duration;
use tokio::sync::Mutex;
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;
use uuid::Uuid;

#[cfg(target_os = "linux")]
pub use self::firewall::FirewallError;
pub use self::isolation::Isolation;
#[cfg(target_os = "linux")]
pub use self::mesh::MeshError;

#[cfg(any(target_os = "linux", test))]
pub const INTERFACE: &str = meridian_proto::node::mesh::INTERFACE;
/// Every node's containers, and the servers' own addresses on the mesh.
#[cfg(any(target_os = "linux", test))]
pub const CONTAINER_RANGE: &str = meridian_proto::node::mesh::ROUTE;
/// The servers' own addresses on the mesh, where the registry is served.
#[cfg(any(target_os = "linux", test))]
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
    /// What the rules among containers were last written from; none until `apply` has written them.
    isolated: Mutex<Option<Isolation>>,
    /// Containers let in as they started, kept while a listing of Docker taken before may miss them.
    admitted: std::sync::Mutex<BTreeMap<Ipv4Addr, (Uuid, Instant)>>,
}

/// Longer than a listing of Docker takes.
const ADMITTED_FOR: Duration = Duration::from_secs(10);

impl fmt::Debug for Firewall {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Firewall").finish_non_exhaustive()
    }
}

impl Firewall {
    pub fn new(shutdown: CancellationToken) -> Self {
        Self {
            shutdown,
            isolated: Mutex::new(None),
            admitted: std::sync::Mutex::new(BTreeMap::new()),
        }
    }

    /// Every rule, written whatever is there, so those lost to a Docker or ufw restart come back.
    /// True if the kernel also shows these rules what passes between two containers of this server.
    #[cfg(target_os = "linux")]
    pub async fn apply(
        &self,
        dns_bridge: Option<&str>,
        isolation: &Isolation,
    ) -> Result<bool, NetworkError> {
        mesh::ensure_rules(&self.shutdown).await?;
        firewall::ensure_rules(dns_bridge, &self.shutdown).await?;
        let isolation = self.with_admitted(isolation.clone());
        let mut isolated = self.isolated.lock().await;
        firewall::isolate(&isolation, &self.shutdown).await?;
        let left = isolated
            .as_ref()
            .map_or_else(Vec::new, |have| have.left(&isolation));
        *isolated = Some(isolation);
        drop(isolated);
        firewall::cut(&left, &self.shutdown).await;
        Ok(firewall::filters_bridge().await)
    }

    #[cfg(not(target_os = "linux"))]
    #[expect(
        clippy::unused_async,
        clippy::unused_async_trait_impl,
        reason = "the same signature as Linux's, which awaits iptables"
    )]
    pub async fn apply(
        &self,
        dns_bridge: Option<&str>,
        isolation: &Isolation,
    ) -> Result<bool, NetworkError> {
        let _ = (dns_bridge, isolation, &self.shutdown);
        Err(NetworkError::NeedsLinux)
    }

    /// Writes the rules among containers again only if who may reach whom has changed. Before
    /// `apply` has written them there is nothing to keep current.
    pub async fn isolate(&self, isolation: &Isolation) -> Result<(), NetworkError> {
        self.change(|_| isolation.clone()).await
    }

    /// Who runs here now, as Docker lists them: taken up between passes, so a container Docker
    /// restarted on another address, or an address another project took, waits for no pass.
    pub async fn relist(&self, local: BTreeMap<Ipv4Addr, Uuid>) -> Result<(), NetworkError> {
        self.change(|have| Isolation {
            local,
            ..have.clone()
        })
        .await
    }

    /// Makes the rules from those in force, under one lock: no change is written over by one
    /// made from what was in force before it.
    async fn change(&self, next: impl FnOnce(&Isolation) -> Isolation) -> Result<(), NetworkError> {
        let mut isolated = self.isolated.lock().await;
        let Some(have) = isolated.as_ref() else {
            return Ok(());
        };
        let isolation = self.with_admitted(next(have));
        if *have == isolation {
            return Ok(());
        }
        let left = have.left(&isolation);
        self.write(&isolation).await?;
        *isolated = Some(isolation);
        drop(isolated);
        self.cut(&left).await;
        Ok(())
    }

    /// A listing taken before a container started still counts it.
    fn with_admitted(&self, mut isolation: Isolation) -> Isolation {
        let mut admitted = self
            .admitted
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        admitted.retain(|_, (_, at)| at.elapsed() < ADMITTED_FOR);
        for (&address, &(project, _)) in admitted.iter() {
            isolation.local.insert(address, project);
        }
        isolation
    }

    /// A container that just started reaches its project, and is reached, before a pass lists it.
    pub async fn admit(&self, address: Ipv4Addr, project: Uuid) -> Result<(), NetworkError> {
        self.admitted
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner)
            .insert(address, (project, Instant::now()));
        let mut isolated = self.isolated.lock().await;
        let Some(have) = isolated.as_ref() else {
            return Ok(());
        };
        if have.local.get(&address) == Some(&project) {
            return Ok(());
        }
        let mut isolation = have.clone();
        isolation.local.insert(address, project);
        let left = have.left(&isolation);
        self.write(&isolation).await?;
        *isolated = Some(isolation);
        drop(isolated);
        self.cut(&left).await;
        Ok(())
    }

    #[cfg(target_os = "linux")]
    async fn cut(&self, addresses: &[Ipv4Addr]) {
        firewall::cut(addresses, &self.shutdown).await;
    }

    #[cfg(not(target_os = "linux"))]
    #[expect(
        clippy::unused_async,
        reason = "the same signature as Linux's, which runs conntrack"
    )]
    async fn cut(&self, addresses: &[Ipv4Addr]) {
        let _ = (addresses, &self.shutdown);
    }

    #[cfg(target_os = "linux")]
    async fn write(&self, isolation: &Isolation) -> Result<(), NetworkError> {
        Ok(firewall::isolate(isolation, &self.shutdown).await?)
    }

    #[cfg(not(target_os = "linux"))]
    #[expect(
        clippy::unused_async,
        clippy::unused_async_trait_impl,
        reason = "the same signature as Linux's, which awaits iptables"
    )]
    async fn write(&self, isolation: &Isolation) -> Result<(), NetworkError> {
        let _ = (isolation, &self.shutdown);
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
