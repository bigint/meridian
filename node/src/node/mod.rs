//! `meridian-node` keeps this server's containers as Meridian wants them: it
//! polls `/agent/desired` every interval with the last revision as its
//! ETag, puts the server on the mesh, deploys each changed unit beside the
//! old container and switches the proxy to it once healthy, removes what
//! Meridian no longer wants, keeps the proxy and the cloudflared connector
//! running, and posts each unit's outcome to `/agent/reports`. Its state
//! file holds the last applied revision and the reports not yet sent.
//!
//! The mesh needs the host's network, `NET_ADMIN` and `/dev/net/tun`: the
//! installer runs `meridian-node` with all three, and the Docker socket.

mod api;
mod deploy;
mod docker;
mod proxy;
mod reconcile;
mod reports;
mod state;
mod tunnel;

use std::fmt;
use std::path::PathBuf;
use std::time::Duration;

use tokio::time::MissedTickBehavior;
use tokio_util::sync::CancellationToken;

use self::docker::DockerError;
use self::reconcile::{Node, PassError};
use self::state::StateError;
use crate::meridian::{self, MeridianError};
use crate::report::report;
use crate::{env_or, mesh};

pub const DEFAULT_DOCKER_HOST: &str = "unix:///var/run/docker.sock";
pub const DEFAULT_STATE_PATH: &str = "/var/lib/meridian-node/state.json";
/// The proxy's image without a tag; a release runs the proxy of its own version.
pub const PROXY_REPO: &str = "ghcr.io/bigint/meridian-proxy";
/// The host's name when meridian-node runs in a container, as the installer mounts it.
const HOST_HOSTNAME_FILE: &str = "/host/etc/hostname";
/// The kernel's own hostname, which is what `uname` says.
const KERNEL_HOSTNAME_FILE: &str = "/proc/sys/kernel/hostname";

/// The User-Agent of a node's requests.
pub fn user_agent() -> String {
    format!("meridian-node/{}", crate::VERSION)
}

/// What `meridian-node` needs, from its flag and the environment.
#[derive(Debug, Clone)]
pub struct Config {
    pub meridian: meridian::Config,
    /// `--interval`: how often to poll Meridian.
    pub interval: Duration,
    /// `DOCKER_HOST`.
    pub docker: DockerHost,
    /// `MERIDIAN_NODE_STATE`.
    pub state_path: PathBuf,
    /// `MERIDIAN_MESH_KEY`: this server's WireGuard private key.
    pub mesh_key: PathBuf,
    /// `MERIDIAN_PROXY_IMAGE`, else the proxy of this release.
    pub proxy_image: String,
    /// `MERIDIAN_CLOUDFLARED_IMAGE`, else the connector meridian-node pins.
    pub cloudflared_image: String,
    /// The host's name, which names this node in its lock.
    pub hostname: String,
}

/// A malformed `meridian-node` setting: a usage error.
#[derive(Debug, thiserror::Error)]
pub enum ConfigError {
    #[error(transparent)]
    Meridian(#[from] meridian::ConfigError),
    #[error(transparent)]
    DockerHost(#[from] DockerHostError),
}

impl Config {
    pub fn from_env(interval: Duration) -> Result<Self, ConfigError> {
        let meridian = meridian::Config::from_env()?;
        let docker = DockerHost::parse(&env_or("DOCKER_HOST", DEFAULT_DOCKER_HOST))?;
        Ok(Self {
            meridian,
            interval,
            docker,
            state_path: env_or("MERIDIAN_NODE_STATE", DEFAULT_STATE_PATH).into(),
            mesh_key: mesh::key_path_from_env(),
            proxy_image: env_or(
                "MERIDIAN_PROXY_IMAGE",
                &format!("{PROXY_REPO}:{}", crate::VERSION),
            ),
            cloudflared_image: env_or("MERIDIAN_CLOUDFLARED_IMAGE", tunnel::DEFAULT_IMAGE),
            hostname: hostname(),
        })
    }
}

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

/// Why `meridian-node` stopped.
#[derive(Debug, thiserror::Error)]
pub enum NodeError {
    #[error("setting up the Meridian client")]
    Meridian(#[from] MeridianError),
    #[error(transparent)]
    Docker(#[from] DockerError),
    #[error(transparent)]
    State(#[from] StateError),
}

/// Runs `meridian-node` until `shutdown`: polls, applies and reports every
/// `config.interval`. A failed pass is logged and the next runs on time.
/// Returns an error only for what retrying can't fix.
pub async fn run(config: Config, shutdown: CancellationToken) -> Result<(), NodeError> {
    let interval = config.interval;
    let mut node = Node::open(config, shutdown.clone()).await?;
    node.start().await;

    let mut ticks = tokio::time::interval(interval);
    ticks.set_missed_tick_behavior(MissedTickBehavior::Delay);
    loop {
        tokio::select! {
            () = shutdown.cancelled() => return Ok(()),
            _ = ticks.tick() => {}
        }
        match node.pass().await {
            Ok(()) | Err(PassError::Cancelled) => {}
            Err(err) => tracing::warn!("pass: {}", report(&err)),
        }
    }
}

/// The host's own name: the mounted `/host/etc/hostname` when meridian-node runs in
/// a container, else the kernel's, else `unknown`.
fn hostname() -> String {
    [HOST_HOSTNAME_FILE, KERNEL_HOSTNAME_FILE]
        .into_iter()
        .filter_map(|path| std::fs::read_to_string(path).ok())
        .map(|name| name.trim().to_owned())
        .find(|name| !name.is_empty())
        .unwrap_or_else(|| "unknown".to_owned())
}
