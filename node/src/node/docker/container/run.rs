use std::time::Duration;

use bollard::container::LogOutput;
use bollard::models::ContainerUpdateBody;
use bollard::query_parameters::{
    LogsOptionsBuilder, RemoveContainerOptions, RenameContainerOptions, StopContainerOptions,
};
use futures_util::StreamExt as _;

use super::Restart;
use crate::node::docker::{CALL_TIMEOUT, DockerError, Engine, api, short, status};

impl Engine {
    pub async fn start(&self, id: &str) -> Result<(), DockerError> {
        self.docker
            .start_container(id, None)
            .await
            .map(drop)
            .map_err(|err| api(format!("start {}", short(id)), err))
    }

    pub async fn stop(&self, id: &str, timeout: Duration) -> Result<(), DockerError> {
        let options = StopContainerOptions {
            t: Some(i32::try_from(timeout.as_secs()).unwrap_or(i32::MAX)),
            ..Default::default()
        };
        // Docker answers once the container exits, which may take the whole stop timeout.
        let after = timeout + CALL_TIMEOUT;
        let stop = self.docker.stop_container(id, Some(options));
        match tokio::time::timeout(after, stop).await {
            Ok(Ok(_)) => Ok(()),
            Ok(Err(err)) => Err(api(format!("stop {}", short(id)), err)),
            Err(_) => Err(DockerError::TimedOut {
                action: format!("stop {}", short(id)),
                after,
            }),
        }
    }

    // Docker restarts an exited `on-failure` container on daemon start, bringing an old version back.
    pub async fn no_restart(&self, id: &str) -> Result<(), DockerError> {
        self.set_restart(id, Restart::No).await
    }

    pub async fn set_restart(&self, id: &str, restart: Restart) -> Result<(), DockerError> {
        let update = ContainerUpdateBody {
            restart_policy: Some(restart.policy()),
            ..Default::default()
        };
        self.docker
            .update_container(id, update)
            .await
            .map_err(|err| api(format!("update {}", short(id)), err))
    }

    pub async fn retire(&self, id: &str, timeout: Duration) -> Result<(), DockerError> {
        self.no_restart(id).await?;
        self.stop(id, timeout).await
    }

    pub async fn remove(&self, id: &str) -> Result<(), DockerError> {
        let options = RemoveContainerOptions {
            force: true,
            ..Default::default()
        };
        match self.docker.remove_container(id, Some(options)).await {
            Ok(()) => Ok(()),
            Err(err) if status(&err) == Some(404) => Ok(()),
            Err(err) => Err(api(format!("remove {}", short(id)), err)),
        }
    }

    pub async fn last_logged(
        &self,
        id: &str,
        since: i64,
        tail: Option<u32>,
        needle: &str,
    ) -> Result<Option<String>, DockerError> {
        let tail = tail.map_or_else(|| "all".to_owned(), |tail| tail.to_string());
        let options = LogsOptionsBuilder::new()
            .stdout(true)
            .stderr(true)
            .since(i32::try_from(since).unwrap_or(0))
            .tail(&tail)
            .build();
        let mut found = None;
        let mut search = |line: &[u8]| {
            if let Some((_, rest)) = String::from_utf8_lossy(line).split_once(needle) {
                found = Some(rest.trim_end().to_owned());
            }
        };
        // A line may span Docker's frames: each stream keeps its partial last line.
        let (mut out, mut err) = (Vec::new(), Vec::new());
        let mut chunks = self.docker.logs(id, Some(options));
        while let Some(chunk) = chunks.next().await {
            let (stream, message) =
                match chunk.map_err(|e| api(format!("logs {}", short(id)), e))? {
                    LogOutput::StdErr { message } => (&mut err, message),
                    LogOutput::StdOut { message }
                    | LogOutput::StdIn { message }
                    | LogOutput::Console { message } => (&mut out, message),
                };
            stream.extend_from_slice(&message);
            if let Some(end) = stream.iter().rposition(|&byte| byte == b'\n') {
                let partial = stream.split_off(end + 1);
                stream.split(|&byte| byte == b'\n').for_each(&mut search);
                *stream = partial;
            }
        }
        search(&out);
        search(&err);
        Ok(found)
    }

    pub async fn rename(&self, id: &str, to: &str) -> Result<(), DockerError> {
        let options = RenameContainerOptions {
            name: to.to_owned(),
        };
        self.docker
            .rename_container(id, options)
            .await
            .map_err(|err| api(format!("rename {} to {to}", short(id)), err))
    }
}
