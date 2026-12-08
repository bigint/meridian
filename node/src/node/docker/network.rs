use std::collections::HashMap;
use std::net::Ipv4Addr;

use bollard::models::{Ipam, IpamConfig, NetworkCreateRequest, NetworkInspect};
use bollard::query_parameters::InspectNetworkOptions;

use super::{DockerError, Engine, api, status};

impl Engine {
    // Docker can't move a network, so one on another subnet is an error.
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
                let configs = configs(network);
                let gateway = gateway(&configs);
                let Some(want) = subnet else {
                    return Ok(gateway);
                };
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
            options: Some(
                [(BRIDGE_NAME, name.to_owned())]
                    .into_iter()
                    .chain(subnet.map(|_| (MTU_OPTION, MESH_MTU.to_owned())))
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
        Ok(gateway(&configs(made)))
    }
}

const BRIDGE_NAME: &str = "com.docker.network.bridge.name";
const MTU_OPTION: &str = "com.docker.network.driver.mtu";
// Under meridian0's 1420 with room to spare, so a container's packet for another node crosses whole,
// even through a relay or over PPPoE.
const MESH_MTU: &str = "1280";

fn configs(network: NetworkInspect) -> Vec<IpamConfig> {
    network
        .ipam
        .and_then(|ipam| ipam.config)
        .unwrap_or_default()
}

fn gateway(configs: &[IpamConfig]) -> Option<Ipv4Addr> {
    configs.iter().find_map(|config| {
        config
            .gateway
            .as_deref()
            .and_then(|gateway| gateway.parse().ok())
            .or_else(|| config.subnet.as_deref().and_then(first_host))
    })
}

fn first_host(subnet: &str) -> Option<Ipv4Addr> {
    let (network, _) = hosts(subnet)?;
    Some(Ipv4Addr::from_bits(network + 1))
}

// Docker hands out the lowest free address, so this is the last it would pick.
pub fn last_host(subnet: &str) -> Option<Ipv4Addr> {
    let (network, len) = hosts(subnet)?;
    Some(Ipv4Addr::from_bits(network | ((u32::MAX >> len) - 1)))
}

fn hosts(subnet: &str) -> Option<(u32, u32)> {
    let (network, len) = subnet.split_once('/')?;
    let network: Ipv4Addr = network.parse().ok()?;
    let len: u32 = len.parse().ok()?;
    if len >= 31 {
        return None;
    }
    Some((network.to_bits() & !(u32::MAX >> len), len))
}
