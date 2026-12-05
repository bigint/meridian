//! Meridian's part of the host's network. Every server is on the tailnet,
//! where the others reach it at its MagicDNS name, and each node's
//! containers have its subnet, `10.211.<node>.0/24`, which the installer has
//! Tailscale advertise as a subnet route without masquerading, so a
//! container keeps its own address on another node. What meridian-node
//! keeps here is the firewall around that, [`Firewall`], with the routing
//! rules that keep other devices' subnet routes off this server's traffic,
//! applied when the private DNS's bridge changes and again every minute to
//! repair what the host lost, and what Tailscale says of this server,
//! [`tailscale`], for its reports.
//!
//! The firewall is Linux's: elsewhere [`Firewall::apply`] says so.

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

/// Tailscale's network interface, which every other server's traffic and
/// every other node's containers' comes in on.
#[cfg(target_os = "linux")]
pub const INTERFACE: &str = "tailscale0";
/// Holds every node's container subnet.
#[cfg(target_os = "linux")]
pub const CONTAINER_RANGE: &str = "10.211.0.0/16";
/// Holds every tailnet address: Tailscale's share of the CGNAT range, where
/// every server, and every other device on the tailnet, is reached.
#[cfg(target_os = "linux")]
pub const TAILNET_RANGE: &str = "100.64.0.0/10";
/// The bridge of BuildKit's Docker network on a builder, where every
/// build's own code runs: kept off every private address, the tailnet and
/// the builder itself. Matched by interface, not address, since a
/// privileged build can forge its source.
#[cfg(target_os = "linux")]
pub const BUILD_BRIDGE: &str = "meridian-build";

/// The firewall could not be applied.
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

/// This server's firewall rules, kept across passes; an `iptables` call
/// stops when the shutdown token is cancelled.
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

    /// Makes Meridian's routing rules and firewall rules stand, letting
    /// this node's containers ask its private DNS when it serves one on the
    /// units' network, whose bridge on the host is `dns_bridge`. Applying
    /// them again only restores what the host lost.
    #[cfg(target_os = "linux")]
    pub async fn apply(&self, dns_bridge: Option<&str>) -> Result<(), NetworkError> {
        routing::ensure_rules(&self.shutdown).await?;
        firewall::ensure_rules(dns_bridge, &self.shutdown).await?;
        Ok(())
    }

    /// The firewall is `ip` and `iptables` on a Linux server; there is
    /// nothing to apply here.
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
