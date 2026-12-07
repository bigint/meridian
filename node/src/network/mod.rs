#[cfg(target_os = "linux")]
mod firewall;
#[cfg(target_os = "linux")]
mod routing;
pub mod tailscale;

use std::fmt;

use tokio_util::sync::CancellationToken;

#[cfg(target_os = "linux")]
pub use self::firewall::FirewallError;
#[cfg(target_os = "linux")]
pub use self::routing::RoutingError;

#[cfg(target_os = "linux")]
pub const INTERFACE: &str = "tailscale0";
#[cfg(target_os = "linux")]
pub const CONTAINER_RANGE: &str = "10.0.0.0/8";
#[cfg(target_os = "linux")]
pub const TAILNET_RANGE: &str = "100.64.0.0/10";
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
    Routing(#[from] RoutingError),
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
        routing::ensure_rules(&self.shutdown).await?;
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
}
