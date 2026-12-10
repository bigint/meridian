use std::collections::HashMap;

use bollard::models::VolumeCreateRequest;
use bollard::query_parameters::RemoveVolumeOptions;
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::UnixStream;

use super::{DockerError, Engine, api, status};

impl Engine {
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

    pub async fn volume_exists(&self, name: &str) -> Result<bool, DockerError> {
        match self.docker.inspect_volume(name).await {
            Ok(_) => Ok(true),
            Err(err) if status(&err) == Some(404) => Ok(false),
            Err(err) => Err(api(format!("inspect volume {name}"), err)),
        }
    }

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

    /// Bytes each volume holds, by name; one Docker can't measure is left out. Bollard can't send
    /// df's `type` list, and without it Docker sizes every image and container too, so this one
    /// request goes to the socket itself.
    pub async fn volume_sizes(&self) -> Result<HashMap<String, u64>, DockerError> {
        const ACTION: &str = "measure volumes";
        let socket = |source| DockerError::Socket {
            action: ACTION.to_owned(),
            source,
        };
        let mut stream = UnixStream::connect(crate::docker::SOCKET)
            .await
            .map_err(socket)?;
        // HTTP/1.0: Docker answers whole and closes, so the body is all that follows the headers.
        stream
            .write_all(b"GET /system/df?type=volume&verbose=1 HTTP/1.0\r\nHost: docker\r\n\r\n")
            .await
            .map_err(socket)?;
        let mut answer = Vec::new();
        stream.read_to_end(&mut answer).await.map_err(socket)?;
        let bad = |answer: &[u8]| DockerError::Answer {
            action: ACTION.to_owned(),
            answer: String::from_utf8_lossy(answer.get(..200).unwrap_or(answer)).into_owned(),
        };
        let split = answer
            .windows(4)
            .position(|w| w == b"\r\n\r\n")
            .ok_or_else(|| bad(&answer))?;
        let (head, body) = answer.split_at(split + 4);
        if !head.starts_with(b"HTTP/1.0 200") && !head.starts_with(b"HTTP/1.1 200") {
            return Err(bad(&answer));
        }
        let usage: serde_json::Value = serde_json::from_slice(body).map_err(|_| bad(&answer))?;
        Ok(usage
            .pointer("/VolumeUsage/Items")
            .and_then(serde_json::Value::as_array)
            .into_iter()
            .flatten()
            .filter_map(|item| {
                let name = item.get("Name")?.as_str()?;
                let size = item.get("UsageData")?.get("Size")?.as_u64()?;
                Some((name.to_owned(), size))
            })
            .collect())
    }
}
