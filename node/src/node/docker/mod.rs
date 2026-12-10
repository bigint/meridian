mod archive;
mod container;
mod image;
mod network;
mod volume;

use std::time::Duration;

use bollard::Docker;
use bollard::errors::Error as BollardError;
use meridian_proto::duration::format_duration;

pub use self::container::{Details, Health, Limits, Restart, Spec, State, Summary, Swap};
pub use self::image::ImageRef;
pub use self::network::last_host;

// A pull's stream isn't bounded by it, only the wait for its first answer.
const CALL_TIMEOUT: Duration = Duration::from_secs(120);

#[derive(Debug, thiserror::Error)]
pub enum DockerError {
    #[error("{action}")]
    Api {
        action: String,
        #[source]
        source: BollardError,
    },
    #[error("create {name}: the name is taken")]
    NameTaken { name: String },
    #[error("network {name} is on {have}, not {want}: remove it, with its containers, to move it")]
    NetworkSubnet {
        name: String,
        have: String,
        want: String,
    },
    #[error("volume {name} is in use by a container")]
    VolumeInUse { name: String },
    #[error("{action}: no answer within {}", format_duration(*after))]
    TimedOut { action: String, after: Duration },
    #[error("{action}: interrupted")]
    Cancelled { action: String },
    #[error("{action}")]
    Socket {
        action: String,
        #[source]
        source: std::io::Error,
    },
    #[error("{action}: Docker answered {answer}")]
    Answer { action: String, answer: String },
}

fn api(action: impl Into<String>, source: BollardError) -> DockerError {
    DockerError::Api {
        action: action.into(),
        source,
    }
}

fn status(err: &BollardError) -> Option<u16> {
    match err {
        BollardError::DockerResponseServerError { status_code, .. } => Some(*status_code),
        _ => None,
    }
}

#[derive(Debug, Clone)]
pub struct Engine {
    docker: Docker,
}

impl Engine {
    pub fn new(docker: Docker) -> Self {
        Self {
            docker: docker.with_timeout(CALL_TIMEOUT),
        }
    }

    // Fewer than the host's in an LXC or under a CPU set.
    pub async fn cpus(&self) -> Result<Option<i64>, DockerError> {
        let info = self.docker.info().await.map_err(|err| api("info", err))?;
        Ok(info.ncpu.filter(|&cpus| cpus > 0))
    }
}

pub use crate::docker::short;
