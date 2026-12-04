//! Named volumes: the one a service with a volume keeps its data in.

use std::collections::HashMap;

use bollard::models::VolumeCreateRequest;
use bollard::query_parameters::RemoveVolumeOptions;

use super::{DockerError, Engine, api, status};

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

    /// Whether volume `name` exists.
    pub async fn volume_exists(&self, name: &str) -> Result<bool, DockerError> {
        match self.docker.inspect_volume(name).await {
            Ok(_) => Ok(true),
            Err(err) if status(&err) == Some(404) => Ok(false),
            Err(err) => Err(api(format!("inspect volume {name}"), err)),
        }
    }

    /// Deletes volume `name` and the data in it; a missing one is fine. A
    /// volume a container still uses, even a stopped one, stays:
    /// [`DockerError::VolumeInUse`].
    pub async fn remove_volume(&self, name: &str) -> Result<(), DockerError> {
        match self
            .docker
            .remove_volume(name, None::<RemoveVolumeOptions>)
            .await
        {
            Ok(()) => Ok(()),
            Err(err) if status(&err) == Some(404) => Ok(()),
            Err(err) if status(&err) == Some(409) => Err(DockerError::VolumeInUse {
                name: name.to_owned(),
            }),
            Err(err) => Err(api(format!("remove volume {name}"), err)),
        }
    }
}
