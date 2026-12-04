//! The bridge network units share.

use bollard::models::{Ipam, IpamConfig, NetworkConnectRequest, NetworkCreateRequest};
use bollard::query_parameters::InspectNetworkOptions;

use super::{DockerError, Engine, api, short, status};

impl Engine {
    /// Makes bridge network `name` unless it exists. With a subnet the
    /// network is made on it, and one already on another subnet is an
    /// error: Docker can't move a network.
    pub async fn ensure_network(
        &self,
        name: &str,
        subnet: Option<&str>,
    ) -> Result<(), DockerError> {
        let found = self
            .docker
            .inspect_network(name, None::<InspectNetworkOptions>)
            .await;
        match found {
            Ok(network) => {
                let Some(want) = subnet else { return Ok(()) };
                let have: Vec<String> = network
                    .ipam
                    .and_then(|ipam| ipam.config)
                    .unwrap_or_default()
                    .into_iter()
                    .filter_map(|config| config.subnet)
                    .collect();
                if have.iter().any(|have| have == want) {
                    return Ok(());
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
            Ok(_) => Ok(()),
            // Made meanwhile by someone else.
            Err(err) if status(&err) == Some(409) => Ok(()),
            Err(err) => Err(api(format!("create network {name}"), err)),
        }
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
