use std::collections::HashMap;

use bollard::models::{EndpointSettings, HealthStatusEnum};
use bollard::query_parameters::{InspectContainerOptions, ListContainersOptions};

use super::{Details, Health, Restart, State, Summary};
use crate::docker::{DockerError, Engine, api, status};

impl Engine {
    pub async fn inspect(&self, name: &str) -> Result<Option<Details>, DockerError> {
        let found = self
            .docker
            .inspect_container(name, None::<InspectContainerOptions>)
            .await;
        let found = match found {
            Ok(found) => found,
            Err(err) if status(&err) == Some(404) => return Ok(None),
            Err(err) => return Err(api(format!("inspect {name}"), err)),
        };
        let restarts = found.restart_count.unwrap_or_default();
        let state = found.state.unwrap_or_default();
        let config = found.config.unwrap_or_default();
        let host = found.host_config.unwrap_or_default();
        let addresses = addresses(
            found
                .network_settings
                .and_then(|settings| settings.networks),
        );
        Ok(Some(Details {
            id: found.id.unwrap_or_default(),
            name: found
                .name
                .map_or_default(|name| name.trim_start_matches('/').to_owned()),
            image: config.image.unwrap_or_default(),
            image_id: found.image.unwrap_or_default(),
            state: state
                .status
                .map_or(State::Unknown, |status| State::parse(status.as_ref())),
            health: state
                .health
                .and_then(|health| health.status)
                .and_then(|status| match status {
                    HealthStatusEnum::STARTING => Some(Health::Starting),
                    HealthStatusEnum::HEALTHY => Some(Health::Healthy),
                    HealthStatusEnum::UNHEALTHY => Some(Health::Unhealthy),
                    _ => None,
                }),
            restarts,
            started_at: state.started_at.unwrap_or_default(),
            finished_at: state.finished_at.unwrap_or_default(),
            labels: config.labels.unwrap_or_default(),
            restart: host
                .restart_policy
                .as_ref()
                .map_or(Restart::No, Restart::parse),
            network_mode: host.network_mode.unwrap_or_default(),
            addresses,
        }))
    }

    /// Every container, running or not.
    pub async fn list_all(&self) -> Result<Vec<Summary>, DockerError> {
        self.list_filtered(HashMap::new()).await
    }

    pub async fn list(&self, labels: &[(&str, &str)]) -> Result<Vec<Summary>, DockerError> {
        let labels = labels
            .iter()
            .map(|(key, value)| format!("{key}={value}"))
            .collect();
        self.list_filtered(HashMap::from([("label".to_owned(), labels)]))
            .await
    }

    pub async fn list_labelled(&self, key: &str) -> Result<Vec<Summary>, DockerError> {
        self.list_filtered(HashMap::from([("label".to_owned(), vec![key.to_owned()])]))
            .await
    }

    /// Every container that mounts the volume, running or not.
    pub async fn list_mounting(&self, volume: &str) -> Result<Vec<Summary>, DockerError> {
        self.list_filtered(HashMap::from([(
            "volume".to_owned(),
            vec![volume.to_owned()],
        )]))
        .await
    }

    async fn list_filtered(
        &self,
        filters: HashMap<String, Vec<String>>,
    ) -> Result<Vec<Summary>, DockerError> {
        let options = ListContainersOptions {
            all: true,
            filters: Some(filters),
            ..Default::default()
        };
        let found = self
            .docker
            .list_containers(Some(options))
            .await
            .map_err(|err| api("list containers", err))?;
        Ok(found
            .into_iter()
            .map(|container| Summary {
                id: container.id.unwrap_or_default(),
                name: container
                    .names
                    .and_then(|names| names.into_iter().next())
                    .map_or_else(String::new, |name| name.trim_start_matches('/').to_owned()),
                image_id: container.image_id.unwrap_or_default(),
                state: container
                    .state
                    .map_or(State::Unknown, |state| State::parse(state.as_ref())),
                labels: container.labels.unwrap_or_default(),
                created: container.created.unwrap_or_default(),
                addresses: addresses(
                    container
                        .network_settings
                        .and_then(|settings| settings.networks),
                ),
            })
            .collect())
    }
}

fn addresses(networks: Option<HashMap<String, EndpointSettings>>) -> HashMap<String, String> {
    networks
        .unwrap_or_default()
        .into_iter()
        .filter_map(|(network, endpoint)| {
            endpoint
                .ip_address
                .filter(|ip| !ip.is_empty())
                .map(|ip| (network, ip))
        })
        .collect()
}
