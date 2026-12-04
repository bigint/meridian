//! Named volumes: the one a service with a volume keeps its data in.

use std::collections::HashMap;

use bollard::models::VolumeCreateRequest;

use super::{DockerError, Engine, api};

impl Engine {
    /// Makes local volume `name` with `labels` unless it exists. Docker
    /// answers with the volume already there, untouched, when it does.
    pub async fn ensure_volume(
        &self,
        name: &str,
        labels: HashMap<String, String>,
    ) -> Result<(), DockerError> {
        let request = VolumeCreateRequest {
            name: Some(name.to_owned()),
            driver: Some("local".to_owned()),
            labels: Some(labels),
            ..Default::default()
        };
        self.docker
            .create_volume(request)
            .await
            .map(drop)
            .map_err(|err| api(format!("create volume {name}"), err))
    }
}
