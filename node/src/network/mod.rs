#[cfg(target_os = "linux")]
mod firewall;
mod isolation;

use std::collections::BTreeMap;
use std::fmt;
use std::net::Ipv4Addr;

use std::time::Duration;
use tokio::sync::{Mutex, MutexGuard};
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;
use uuid::Uuid;

#[cfg(target_os = "linux")]
pub use self::firewall::FirewallError;
pub use self::isolation::Isolation;

/// Every node's containers.
#[cfg(target_os = "linux")]
pub const CONTAINER_RANGE: &str = meridian_proto::node::network::CONTAINER_RANGE;
// Matched by interface, not address: a privileged build can forge its source.
#[cfg(target_os = "linux")]
pub const BUILD_BRIDGE: &str = "meridian-build";
/// The Docker network apps, the proxy and the tunnel join; its bridge has the same name.
pub const NETWORK: &str = "meridian";
/// Every private, CGNAT and link-local address: the LAN, the private network, cloud metadata.
#[cfg(target_os = "linux")]
pub const PRIVATE_RANGES: [&str; 5] = [
    "10.0.0.0/8",
    "172.16.0.0/12",
    "192.168.0.0/16",
    "100.64.0.0/10",
    "169.254.0.0/16",
];

#[derive(Debug, thiserror::Error)]
pub enum NetworkError {
    #[cfg(not(target_os = "linux"))]
    #[error("Meridian's firewall needs Linux")]
    NeedsLinux,
    #[cfg(target_os = "linux")]
    #[error(transparent)]
    Firewall(#[from] FirewallError),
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
        firewall::ensure_rules(dns_bridge, isolation.interface.as_deref(), &self.shutdown).await?;
        let isolation = self.with_admitted(isolation.clone());
        self.put(self.isolated.lock().await, isolation).await?;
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
        let isolated = self.isolated.lock().await;
        let Some(have) = isolated.as_ref() else {
            return Ok(());
        };
        let isolation = self.with_admitted(next(have));
        if *have == isolation {
            return Ok(());
        }
        self.put(isolated, isolation).await
    }

    /// Writes `isolation`, keeps it as the rules in force, then cuts the connections of addresses
    /// that left a project or this server.
    async fn put(
        &self,
        mut isolated: MutexGuard<'_, Option<Isolation>>,
        isolation: Isolation,
    ) -> Result<(), NetworkError> {
        let left = isolated
            .as_ref()
            .map_or_else(Vec::new, |have| have.left(&isolation));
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
        self.change(Isolation::clone).await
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
}
