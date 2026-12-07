use std::time::Duration;

use bollard::models::{ContainerCreateBody, HostConfig, Mount, MountType, MountVolumeOptions};
use bollard::query_parameters::{
    CreateContainerOptions, DownloadFromContainerOptions, InspectContainerOptions,
    UploadToContainerOptions,
};
use bytes::Bytes;
use futures_util::{Stream, StreamExt as _};

use super::{DockerError, Engine, api, short, status};

impl Engine {
    pub async fn mount_of(&self, id: &str, volume: &str) -> Result<Option<String>, DockerError> {
        let found = match self
            .docker
            .inspect_container(id, None::<InspectContainerOptions>)
            .await
        {
            Ok(found) => found,
            Err(err) if status(&err) == Some(404) => return Ok(None),
            Err(err) => return Err(api(format!("inspect {}", short(id)), err)),
        };
        Ok(found
            .mounts
            .unwrap_or_default()
            .into_iter()
            .find(|mount| mount.name.as_deref() == Some(volume))
            .and_then(|mount| mount.destination))
    }

    // Entries are named `./…`, the directory itself first.
    pub fn archive(
        &self,
        id: &str,
        path: &str,
    ) -> impl Stream<Item = Result<Bytes, DockerError>> + Send + 'static {
        let options = DownloadFromContainerOptions {
            path: format!("{}/.", path.trim_end_matches('/')),
        };
        let action = format!("archive {path} of {}", short(id));
        self.docker
            .download_from_container(id, Some(options))
            .map(move |chunk| chunk.map_err(|err| api(action.clone(), err)))
    }

    // No timeout: Docker answers once all of it is unpacked.
    pub async fn unpack(
        &self,
        id: &str,
        path: &str,
        tar: impl Stream<Item = Result<Bytes, std::io::Error>> + Send + 'static,
    ) -> Result<(), DockerError> {
        let options = UploadToContainerOptions {
            path: path.to_owned(),
            copy_uidgid: Some("1".to_owned()),
            ..Default::default()
        };
        self.docker
            .clone()
            .with_timeout(Duration::MAX)
            .upload_to_container(id, Some(options), bollard::body_try_stream(tar))
            .await
            .map_err(|err| api(format!("unpack into {path} of {}", short(id)), err))
    }

    pub async fn create_holder(
        &self,
        name: &str,
        image: &str,
        volume: &str,
        path: &str,
    ) -> Result<String, DockerError> {
        let body = ContainerCreateBody {
            image: Some(image.to_owned()),
            cmd: Some(vec!["true".to_owned()]),
            host_config: Some(HostConfig {
                mounts: Some(vec![Mount {
                    target: Some(path.to_owned()),
                    source: Some(volume.to_owned()),
                    typ: Some(MountType::VOLUME),
                    // An empty volume isn't filled from the image.
                    volume_options: Some(MountVolumeOptions {
                        no_copy: Some(true),
                        ..Default::default()
                    }),
                    ..Default::default()
                }]),
                network_mode: Some("none".to_owned()),
                ..Default::default()
            }),
            ..Default::default()
        };
        let options = CreateContainerOptions {
            name: Some(name.to_owned()),
            ..Default::default()
        };
        self.docker
            .create_container(Some(options), body)
            .await
            .map(|created| created.id)
            .map_err(|err| api(format!("create {name}"), err))
    }
}
