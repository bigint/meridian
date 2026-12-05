//! The few Docker Engine calls `meridian-node` makes, on bollard, with answers
//! cut down to what the node reads. A missing container is `None` rather
//! than an error, and a name already taken is its own error, because the
//! callers decide on both.

mod container;
mod image;
mod network;
mod volume;

use std::time::Duration;

use bollard::Docker;
use bollard::errors::Error as BollardError;
use meridian_proto::duration::format_duration;

pub use self::container::{Health, Limits, Restart, Spec, State, Summary};
pub use self::image::ImageRef;

/// How long Docker has to answer a call before it fails. A pull's stream
/// is not bounded by it, only the wait for its first answer.
const CALL_TIMEOUT: Duration = Duration::from_secs(120);

/// A Docker call failed.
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
    #[error(
        "network {name}'s bridge is {have}, not {name}: remove it, with its containers, to rename it"
    )]
    NetworkBridge { name: String, have: String },
    #[error("volume {name} is in use by a container")]
    VolumeInUse { name: String },
    #[error("{action}: no answer within {}", format_duration(*after))]
    TimedOut { action: String, after: Duration },
    #[error("{action}: interrupted")]
    Cancelled { action: String },
}

/// A Docker call that failed with `source` while doing `action`.
fn api(action: impl Into<String>, source: BollardError) -> DockerError {
    DockerError::Api {
        action: action.into(),
        source,
    }
}

/// The HTTP status Docker answered with, when it answered.
fn status(err: &BollardError) -> Option<u16> {
    match err {
        BollardError::DockerResponseServerError { status_code, .. } => Some(*status_code),
        _ => None,
    }
}

/// The host's Docker Engine. Cheap to clone.
#[derive(Debug)]
pub struct Engine {
    docker: Docker,
}

impl Engine {
    /// The deploys' calls on the shared connection, each bounded by
    /// [`CALL_TIMEOUT`].
    pub fn new(docker: Docker) -> Self {
        Self {
            docker: docker.with_timeout(CALL_TIMEOUT),
        }
    }

    /// How many CPUs Docker can run containers on: the host's, or fewer in
    /// an LXC or under a CPU set. None when Docker doesn't say.
    pub async fn cpus(&self) -> Result<Option<i64>, DockerError> {
        let info = self.docker.info().await.map_err(|err| api("info", err))?;
        Ok(info.ncpu.filter(|&cpus| cpus > 0))
    }
}

pub use crate::docker::short;
