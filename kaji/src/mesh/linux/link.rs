//! `wg0` as a network link, through rtnetlink: finding or making it, its
//! address, MTU and state, and the routes through it.

use std::collections::HashSet;
use std::net::{IpAddr, Ipv4Addr};

use futures_util::TryStreamExt as _;
use ipnet::{IpNet, Ipv4Net};
use netlink_packet_route::link::{InfoKind, LinkAttribute, LinkInfo, LinkMessage};
use netlink_packet_route::route::{RouteAddress, RouteAttribute, RouteHeader, RouteMessage};
use nix::errno::Errno;
use rtnetlink::{Handle, LinkUnspec, LinkWireguard, RouteMessageBuilder};
use tokio::task::JoinHandle;

use super::ApplyError;
use crate::mesh::{INTERFACE, MTU};

/// [`crate::mesh::CONTAINER_RANGE`], as a network.
const CONTAINERS: Ipv4Net = Ipv4Net::new_assert(Ipv4Addr::new(10, 211, 0, 0), 16);

/// An rtnetlink connection, closed when dropped.
pub(super) struct Netlink {
    pub handle: Handle,
    connection: JoinHandle<()>,
}

impl Netlink {
    pub(super) fn connect() -> Result<Self, ApplyError> {
        let (connection, handle, _) = rtnetlink::new_connection().map_err(ApplyError::Netlink)?;
        Ok(Self {
            handle,
            connection: tokio::spawn(connection),
        })
    }
}

impl Drop for Netlink {
    fn drop(&mut self) {
        self.connection.abort();
    }
}

/// `wg0` as it is now.
#[derive(Debug, Clone, Copy)]
pub(super) struct Link {
    pub index: u32,
    /// The kernel's own WireGuard, rather than a TUN device a userspace
    /// WireGuard serves.
    pub kernel: bool,
}

impl Link {
    /// `wg0`, if there is one.
    pub(super) async fn find(handle: &Handle) -> Result<Option<Self>, ApplyError> {
        let mut links = handle
            .link()
            .get()
            .match_name(INTERFACE.to_owned())
            .execute();
        match links.try_next().await {
            Ok(Some(link)) => Ok(Some(Self {
                index: link.header.index,
                kernel: is_wireguard(&link),
            })),
            Ok(None) => Ok(None),
            Err(rtnetlink::Error::NetlinkError(err))
                if err.raw_code() == -(Errno::ENODEV as i32) =>
            {
                Ok(None)
            }
            Err(source) => Err(ApplyError::FindLink(source)),
        }
    }

    /// Makes `wg0` the kernel's WireGuard; fails when the kernel has no
    /// WireGuard module.
    pub(super) async fn add_kernel(handle: &Handle) -> Result<(), rtnetlink::Error> {
        handle
            .link()
            .add(LinkWireguard::new(INTERFACE).build())
            .execute()
            .await
    }

    /// Puts `address` on `wg0`, in place of the same address with another
    /// prefix.
    pub(super) async fn set_address(
        self,
        handle: &Handle,
        address: IpNet,
    ) -> Result<(), ApplyError> {
        handle
            .address()
            .add(self.index, address.addr(), address.prefix_len())
            .replace()
            .execute()
            .await
            .map_err(|source| ApplyError::SetAddress { address, source })
    }

    /// Sets [`MTU`] and brings `wg0` up.
    pub(super) async fn set_up(self, handle: &Handle) -> Result<(), ApplyError> {
        handle
            .link()
            .set(LinkUnspec::new_with_index(self.index).mtu(MTU).up().build())
            .execute()
            .await
            .map_err(ApplyError::SetUp)
    }

    /// Routes `want` through `wg0`, and drops the container-subnet routes
    /// on `wg0` that are no longer wanted.
    pub(super) async fn sync_routes(
        self,
        handle: &Handle,
        want: &[IpNet],
    ) -> Result<(), ApplyError> {
        for &destination in want {
            let route = RouteMessageBuilder::<IpAddr>::new()
                .destination_prefix(destination.addr(), destination.prefix_len())
                .map_err(|_| ApplyError::BadRoute(destination))?
                .output_interface(self.index)
                .build();
            handle
                .route()
                .add(route)
                .replace()
                .execute()
                .await
                .map_err(|source| ApplyError::Route {
                    destination,
                    source,
                })?;
        }

        let keep: HashSet<IpNet> = want.iter().copied().collect();
        let routes: Vec<RouteMessage> = handle
            .route()
            .get(RouteMessageBuilder::<Ipv4Addr>::new().build())
            .execute()
            .try_collect()
            .await
            .map_err(ApplyError::ListRoutes)?;
        for route in routes {
            let Some(destination) = self.container_route(&route) else {
                continue;
            };
            if keep.contains(&destination) {
                continue;
            }
            handle
                .route()
                .del(route)
                .execute()
                .await
                .map_err(|source| ApplyError::DropRoute {
                    destination,
                    source,
                })?;
        }
        Ok(())
    }

    /// `route`'s destination, when it is a main-table route through `wg0`
    /// into the container range.
    fn container_route(self, route: &RouteMessage) -> Option<IpNet> {
        if route.header.table != RouteHeader::RT_TABLE_MAIN {
            return None;
        }
        let mut through_wg0 = false;
        let mut destination = None;
        for attribute in &route.attributes {
            match attribute {
                RouteAttribute::Oif(index) => through_wg0 = *index == self.index,
                RouteAttribute::Destination(RouteAddress::Inet(ip)) => destination = Some(*ip),
                _ => {}
            }
        }
        let ip = destination?;
        if !through_wg0 || !CONTAINERS.contains(&ip) {
            return None;
        }
        Ipv4Net::new(ip, route.header.destination_prefix_length)
            .ok()
            .map(IpNet::V4)
    }
}

fn is_wireguard(link: &LinkMessage) -> bool {
    link.attributes.iter().any(|attribute| {
        matches!(attribute, LinkAttribute::LinkInfo(info)
            if info.iter().any(|info| matches!(info, LinkInfo::Kind(InfoKind::Wireguard))))
    })
}
