//! The bridge network units share.

use std::collections::HashMap;
use std::net::Ipv4Addr;

use bollard::models::{
    Ipam, IpamConfig, NetworkConnectRequest, NetworkCreateRequest, NetworkInspect,
};
use bollard::query_parameters::InspectNetworkOptions;

use super::{DockerError, Engine, api, short, status};

impl Engine {
    /// Makes bridge network `name` unless it exists, and returns its IPv4
    /// gateway: the bridge's own address on the host, none when Docker
    /// gives it none. The bridge is named `name` too, so the mesh's
    /// firewall can match what comes in on it. With a subnet the network is
    /// made on it, and one already on another subnet, or on a bridge named
    /// otherwise, is an error: Docker can't move or rename a network.
    pub async fn ensure_network(
        &self,
        name: &str,
        subnet: Option<&str>,
    ) -> Result<Option<Ipv4Addr>, DockerError> {
        let found = self
            .docker
            .inspect_network(name, None::<InspectNetworkOptions>)
            .await;
        match found {
            Ok(network) => {
                let bridge = network
                    .options
                    .as_ref()
                    .and_then(|options| options.get(BRIDGE_NAME))
                    .cloned();
                let configs = configs(network);
                let gateway = gateway(&configs);
                let Some(want) = subnet else {
                    return Ok(gateway);
                };
                if bridge.as_deref() != Some(name) {
                    return Err(DockerError::NetworkBridge {
                        name: name.to_owned(),
                        have: bridge.unwrap_or_else(|| "named by Docker".to_owned()),
                    });
                }
                let have: Vec<String> = configs
                    .into_iter()
                    .filter_map(|config| config.subnet)
                    .collect();
                if have.iter().any(|have| have == want) {
                    return Ok(gateway);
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
            options: Some(HashMap::from([(BRIDGE_NAME.to_owned(), name.to_owned())])),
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
        Ok(gateway(&configs(made)))
    }

    /// Attaches container `id` to network `name`, as `docker network
    /// connect` does.
    pub async fn connect_network(&self, name: &str, id: &str) -> Result<(), DockerError> {
        let request = NetworkConnectRequest {
            container: id.to_owned(),
            endpoint_config: None,
        };
        self.docker
            .connect_network(name, request)
            .await
            .map_err(|err| api(format!("connect {} to {name}", short(id)), err))
    }
}

/// The network option that names its bridge on the host.
const BRIDGE_NAME: &str = "com.docker.network.bridge.name";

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
    let (network, len) = subnet.split_once('/')?;
    let network: Ipv4Addr = network.parse().ok()?;
    let len: u32 = len.parse().ok()?;
    if len >= 31 {
        return None;
    }
    Some(Ipv4Addr::from_bits(network.to_bits().checked_add(1)?))
}
