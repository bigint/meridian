//! The few Docker Engine calls `meridian-node` makes, on bollard, with answers
//! cut down to what the node reads. A missing container is `None` rather
//! than an error, and a name already taken is its own error, because the
//! callers decide on both.

mod container;
mod exec;
mod image;
mod network;

use std::time::Duration;

use bollard::Docker;
use bollard::errors::Error as BollardError;
use meridian_proto::duration::format_duration;

pub use self::container::{Details, Health, Restart, Spec, State, Summary};
pub use self::exec::ExecOutput;
pub use self::image::ImageRef;
use super::DockerHost;

/// How long Docker has to answer a call before it fails. A pull's or an
/// exec's stream is not bounded by it, only the wait for its first answer.
const CALL_TIMEOUT: Duration = Duration::from_secs(120);

/// A Docker call failed.
#[derive(Debug, thiserror::Error)]
pub enum DockerError {
    #[error("connect to Docker at {host}")]
    Connect {
        host: String,
        #[source]
        source: BollardError,
    },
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
#[derive(Debug, Clone)]
pub struct Engine {
    docker: Docker,
}

impl Engine {
    /// Connects to `host` and settles on the API version both sides speak:
    /// daemons refuse a version above their own, and new ones any below
    /// 1.44.
    pub async fn connect(host: &DockerHost) -> Result<Self, DockerError> {
        let connect = |source| DockerError::Connect {
            host: host.to_string(),
            source,
        };
        let version = bollard::API_DEFAULT_VERSION;
        let timeout = CALL_TIMEOUT.as_secs();
        let docker = match host {
            DockerHost::Unix(path) => {
                Docker::connect_with_unix(&path.to_string_lossy(), timeout, version)
            }
            DockerHost::Tcp(addr) => Docker::connect_with_http(addr, timeout, version),
        }
        .map_err(connect)?;
        let docker = docker.negotiate_version().await.map_err(connect)?;
        Ok(Self { docker })
    }
}

/// A container id cut to Docker's short form, for messages.
pub fn short(id: &str) -> &str {
    id.get(..12).unwrap_or(id)
}
