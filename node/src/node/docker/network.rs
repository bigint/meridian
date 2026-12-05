//! The bridge network units share.

use std::collections::HashMap;
use std::net::Ipv4Addr;

use bollard::models::{
    EndpointSettings, Ipam, IpamConfig, NetworkConnectRequest, NetworkCreateRequest, NetworkInspect,
};
use bollard::query_parameters::InspectNetworkOptions;

use super::container::ipam;
use super::{DockerError, Engine, api, short, status};

/// A network as the host has it.
#[derive(Debug)]
pub struct Network {
    /// Its IPv4 gateway: the bridge's own address on the host; none when
    /// Docker gives it none.
    pub gateway: Option<Ipv4Addr>,
    /// Its bridge's interface on the host; none when Docker doesn't say.
    pub bridge: Option<String>,
}

impl Engine {
    /// Makes bridge network `name` unless it exists, and returns its
    /// gateway and bridge. One this makes has its bridge named `name` too;
    /// one made otherwise, as by an older meridian-node, keeps the bridge
    /// Docker named for it, which is used as it is: renaming it would take
    /// the network from under every container on it. With a subnet the
    /// network is made on it, and one already on another subnet is an
    /// error: Docker can't move a network. With none, a missing one is made
    /// on Docker's own pool, which is only right on a server that isn't a
    /// node: on a node, each pass makes the network on its subnet before
    /// anything joins it. One made on a subnet has the tailnet's MTU,
    /// [`TAILNET_MTU`], so a container's packet for another node fits
    /// `tailscale0` whole.
    pub async fn ensure_network(
        &self,
        name: &str,
        subnet: Option<&str>,
    ) -> Result<Network, DockerError> {
        let found = self
            .docker
            .inspect_network(name, None::<InspectNetworkOptions>)
            .await;
        match found {
            Ok(network) => {
                let bridge = bridge(&network);
                let configs = configs(network);
                let gateway = gateway(&configs);
                let Some(want) = subnet else {
                    return Ok(Network { gateway, bridge });
                };
                let have: Vec<String> = configs
                    .into_iter()
                    .filter_map(|config| config.subnet)
                    .collect();
                if have.iter().any(|have| have == want) {
                    return Ok(Network { gateway, bridge });
                }
                return Err(DockerError::NetworkSubnet {
                    name: name.to_owned(),
                    have: have.join(", "),
                    want: want.to_owned(),
                });
            }
            Err(err) if status(&err) == Some(404) => {}
            Err(err) => return Err(api(format!("inspect network {name}"), err)),
        }
        let request = NetworkCreateRequest {
            name: name.to_owned(),
            driver: Some("bridge".to_owned()),
            options: Some(
                [(BRIDGE_NAME, name.to_owned())]
                    .into_iter()
                    .chain(subnet.map(|_| (MTU_OPTION, TAILNET_MTU.to_owned())))
                    .map(|(key, value)| (key.to_owned(), value))
                    .collect::<HashMap<_, _>>(),
            ),
            ipam: subnet.map(|subnet| Ipam {
                config: Some(vec![IpamConfig {
                    subnet: Some(subnet.to_owned()),
                    ..Default::default()
                }]),
                ..Default::default()
            }),
            ..Default::default()
        };
        match self.docker.create_network(request).await {
            // Made meanwhile by someone else.
            Ok(_) => {}
            Err(err) if status(&err) == Some(409) => {}
            Err(err) => return Err(api(format!("create network {name}"), err)),
        }
        let made = self
            .docker
            .inspect_network(name, None::<InspectNetworkOptions>)
            .await
            .map_err(|err| api(format!("inspect network {name}"), err))?;
        Ok(Network {
            bridge: bridge(&made),
            gateway: gateway(&configs(made)),
        })
    }

    /// Attaches container `id` to network `name`, as `docker network
    /// connect` does, at `address` when there is one, else at the first
    /// free one.
    pub async fn connect_network(
        &self,
        name: &str,
        id: &str,
        address: Option<Ipv4Addr>,
    ) -> Result<(), DockerError> {
        let request = NetworkConnectRequest {
            container: id.to_owned(),
            endpoint_config: address.map(|address| EndpointSettings {
                ipam_config: Some(ipam(address)),
                ..Default::default()
            }),
        };
        self.docker
            .connect_network(name, request)
            .await
            .map_err(|err| api(format!("connect {} to {name}", short(id)), err))
    }
}

/// The network option that names its bridge on the host.
const BRIDGE_NAME: &str = "com.docker.network.bridge.name";
/// Docker's option for a bridge network's MTU.
const MTU_OPTION: &str = "com.docker.network.driver.mtu";
/// The MTU of `tailscale0`, which the units' network takes, as the
/// installer makes it too: Tailscale doesn't clamp TCP's segment size for a
/// subnet's traffic, and a larger packet would be cut in two or dropped on
/// its way to another node.
const TAILNET_MTU: &str = "1280";

/// The interface of a network's bridge on the host: the one its options
/// name, else the one Docker names for it, `br-` and the first 12 hex
/// digits of its id.
fn bridge(network: &NetworkInspect) -> Option<String> {
    let named = network
        .options
        .as_ref()
        .and_then(|options| options.get(BRIDGE_NAME))
        .filter(|name| !name.is_empty());
    match named {
        Some(name) => Some(name.clone()),
        None => network
            .id
            .as_deref()
            .and_then(|id| id.get(..12))
            .map(|id| format!("br-{id}")),
    }
}

/// A network's address pools, as its IPAM says.
fn configs(network: NetworkInspect) -> Vec<IpamConfig> {
    network
        .ipam
        .and_then(|ipam| ipam.config)
        .unwrap_or_default()
}

/// The first IPv4 gateway among a network's pools; for a pool that names
/// none, the first address of its subnet, where Docker puts the bridge.
fn gateway(configs: &[IpamConfig]) -> Option<Ipv4Addr> {
    configs.iter().find_map(|config| {
        config
            .gateway
            .as_deref()
            .and_then(|gateway| gateway.parse().ok())
            .or_else(|| config.subnet.as_deref().and_then(first_host))
    })
}

/// The first host address of IPv4 subnet `a.b.c.d/len`: Docker's default
/// gateway.
fn first_host(subnet: &str) -> Option<Ipv4Addr> {
    let (network, _) = hosts(subnet)?;
    Some(Ipv4Addr::from_bits(network + 1))
}

/// The last host address of IPv4 subnet `a.b.c.d/len`, the one before its
/// broadcast: the last Docker hands out on its own, since it gives each
/// container the lowest free address.
pub fn last_host(subnet: &str) -> Option<Ipv4Addr> {
    let (network, len) = hosts(subnet)?;
    Some(Ipv4Addr::from_bits(network | ((u32::MAX >> len) - 1)))
}

/// IPv4 subnet `a.b.c.d/len` as its network's bits and `len`, for one with
/// host addresses beside its network and broadcast.
fn hosts(subnet: &str) -> Option<(u32, u32)> {
    let (network, len) = subnet.split_once('/')?;
    let network: Ipv4Addr = network.parse().ok()?;
    let len: u32 = len.parse().ok()?;
    if len >= 31 {
        return None;
    }
    // The network's own bits, whatever host bits `subnet` names.
    Some((network.to_bits() & !(u32::MAX >> len), len))
}
