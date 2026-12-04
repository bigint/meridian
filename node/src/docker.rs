//! The host's Docker Engine: one connection, which `meridian-node`'s
//! deploys and its agent share. Each keeps its own calls and timeouts on
//! top of it: the deploys' in `node::docker`, the agent's reads in
//! `agent::docker`.

use std::fmt;
use std::path::PathBuf;

use bollard::errors::Error as BollardError;

use crate::env_or;

pub const DEFAULT_HOST: &str = "unix:///var/run/docker.sock";

/// Where the Docker daemon listens, as `DOCKER_HOST` names it.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum DockerHost {
    /// `unix://<path>`.
    Unix(PathBuf),
    /// `tcp://<host:port>`, plain HTTP.
    Tcp(String),
}

/// A `DOCKER_HOST` meridian-node can't dial.
#[derive(Debug, thiserror::Error)]
pub enum DockerHostError {
    #[error("DOCKER_HOST must start with unix:// or tcp:// (got {0:?})")]
    Scheme(String),
    #[error("DOCKER_HOST {0:?} has no address")]
    NoAddress(String),
}

impl DockerHost {
    /// `DOCKER_HOST`, else [`DEFAULT_HOST`].
    pub fn from_env() -> Result<Self, DockerHostError> {
        Self::parse(&env_or("DOCKER_HOST", DEFAULT_HOST))
    }

    pub fn parse(value: &str) -> Result<Self, DockerHostError> {
        let host = if let Some(path) = value.strip_prefix("unix://") {
            Self::Unix(path.into())
        } else if let Some(addr) = value.strip_prefix("tcp://") {
            Self::Tcp(addr.to_owned())
        } else {
            return Err(DockerHostError::Scheme(value.to_owned()));
        };
        let empty = match &host {
            Self::Unix(path) => path.as_os_str().is_empty(),
            Self::Tcp(addr) => addr.is_empty(),
        };
        if empty {
            return Err(DockerHostError::NoAddress(value.to_owned()));
        }
        Ok(host)
    }
}

impl fmt::Display for DockerHost {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Unix(path) => write!(f, "unix://{}", path.display()),
            Self::Tcp(addr) => write!(f, "tcp://{addr}"),
        }
    }
}

/// Docker couldn't be reached.
#[derive(Debug, thiserror::Error)]
#[error("connect to Docker at {host}")]
pub struct ConnectError {
    host: String,
    #[source]
    source: BollardError,
}

/// Connects to `host` and settles on the API version both sides speak:
/// daemons refuse a version above their own, and new ones any below 1.44.
/// The client is cheap to clone; each user sets its own timeout on its
/// clone.
pub async fn connect(host: &DockerHost) -> Result<bollard::Docker, ConnectError> {
    let error = |source| ConnectError {
        host: host.to_string(),
        source,
    };
    let version = bollard::API_DEFAULT_VERSION;
    // Each user replaces this with its own.
    let timeout = 120;
    let docker = match host {
        DockerHost::Unix(path) => {
            bollard::Docker::connect_with_unix(&path.to_string_lossy(), timeout, version)
        }
        DockerHost::Tcp(addr) => bollard::Docker::connect_with_http(addr, timeout, version),
    }
    .map_err(error)?;
    docker.negotiate_version().await.map_err(error)
}

/// A container id cut to Docker's short form, as the docker CLI shows it,
/// for messages and log lines.
pub fn short(id: &str) -> &str {
    id.get(..12).unwrap_or(id)
}
