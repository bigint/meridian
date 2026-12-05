//! The mesh on Linux: `wg0` made and configured, kernel first, its address,
//! MTU and routes through rtnetlink, and the firewall through `iptables`.

mod firewall;
mod kernel;
mod link;
mod plan;
mod userspace;

use ipnet::IpNet;
use meridian_proto::node;
use tokio_util::sync::CancellationToken;

use self::firewall::FirewallError;
use self::kernel::KernelError;
use self::link::{Link, Netlink};
use self::plan::Wanted;
pub use self::userspace::Userspace;
use self::userspace::UserspaceError;
use super::INTERFACE;
use super::key::PrivateKey;

/// Applying the mesh failed; the next pass tries again.
#[derive(Debug, thiserror::Error)]
pub enum ApplyError {
    #[error("mesh address {address:?}")]
    Address {
        address: String,
        #[source]
        source: ipnet::AddrParseError,
    },
    #[error("peer {peer}: not a WireGuard public key")]
    PeerKey { peer: String },
    #[error("peer {peer}: not a WireGuard preshared key")]
    PresharedKey { peer: String },
    #[error("peer {peer}: endpoint {endpoint:?}")]
    Endpoint {
        peer: String,
        endpoint: String,
        #[source]
        source: std::io::Error,
    },
    #[error("peer {peer}: allowed IP {cidr:?}")]
    AllowedIp {
        peer: String,
        cidr: String,
        #[source]
        source: ipnet::AddrParseError,
    },
    #[error("opening rtnetlink")]
    Netlink(#[source] std::io::Error),
    #[error("finding {INTERFACE}")]
    FindLink(#[source] rtnetlink::Error),
    #[error("{INTERFACE} is there but isn't WireGuard")]
    NotWireguard,
    #[error("{INTERFACE} went away after it was made")]
    LinkGone,
    #[error("no kernel WireGuard ({kernel}) and no userspace one")]
    NoWireguard {
        kernel: rtnetlink::Error,
        #[source]
        userspace: UserspaceError,
    },
    #[error("configuring {INTERFACE} in the kernel")]
    Kernel(#[source] KernelError),
    #[error("configuring {INTERFACE} in userspace")]
    Userspace(#[source] UserspaceError),
    #[error("address {address}")]
    SetAddress {
        address: IpNet,
        #[source]
        source: rtnetlink::Error,
    },
    #[error("MTU and up")]
    SetUp(#[source] rtnetlink::Error),
    #[error("route {0} is not a route")]
    BadRoute(IpNet),
    #[error("route {destination}")]
    Route {
        destination: IpNet,
        #[source]
        source: rtnetlink::Error,
    },
    #[error("listing routes")]
    ListRoutes(#[source] rtnetlink::Error),
    #[error("dropping route {destination}")]
    DropRoute {
        destination: IpNet,
        #[source]
        source: rtnetlink::Error,
    },
    #[error(transparent)]
    Firewall(#[from] FirewallError),
}

/// Makes `wg0` match `mesh`, starting the userspace device in `userspace`
/// when the kernel can't make one, and the firewall with it, letting in
/// the private DNS from `dns_bridge`.
pub(super) async fn apply(
    key: &PrivateKey,
    mesh: &node::Mesh,
    dns_bridge: Option<&str>,
    userspace: &mut Option<Userspace>,
    shutdown: &CancellationToken,
) -> Result<(), ApplyError> {
    let wanted = Wanted::resolve(mesh).await?;
    let netlink = Netlink::connect()?;
    let handle = &netlink.handle;
    let link = ensure_link(handle, userspace).await?;
    if link.kernel {
        kernel::configure(key, &wanted)
            .await
            .map_err(ApplyError::Kernel)?;
    } else if let Some(device) = userspace {
        device
            .configure(key, &wanted)
            .await
            .map_err(ApplyError::Userspace)?;
    } else {
        return Err(ApplyError::NotWireguard);
    }
    link.set_address(handle, wanted.address).await?;
    link.set_up(handle).await?;
    link.sync_routes(handle, &wanted.routes).await?;
    firewall::ensure_rules(dns_bridge, shutdown).await?;
    Ok(())
}

/// `wg0`, made if it is missing: the kernel's WireGuard when the kernel has
/// the module, else the userspace device in this process.
async fn ensure_link(
    handle: &rtnetlink::Handle,
    userspace: &mut Option<Userspace>,
) -> Result<Link, ApplyError> {
    if let Some(link) = Link::find(handle).await? {
        return Ok(link);
    }
    // Whatever device served the old wg0 is gone with it.
    *userspace = None;
    if let Err(kernel) = Link::add_kernel(handle).await {
        let device = Userspace::start()
            .await
            .map_err(|userspace| ApplyError::NoWireguard { kernel, userspace })?;
        tracing::info!("no WireGuard in the kernel: running {INTERFACE} in userspace");
        *userspace = Some(device);
    }
    Link::find(handle).await?.ok_or(ApplyError::LinkGone)
}
