//! `meridian-node` keeps this server's containers as Meridian wants them: it
//! polls `/agent/desired` every interval with the last revision as its
//! ETag, puts the server on the mesh, deploys each changed unit beside the
//! old container (after it, for a unit with a volume) and switches the
//! proxy to it once healthy, removes what
//! Meridian no longer wants, keeps the proxy and the cloudflared connector
//! running, answers its containers' DNS with services' private names, and
//! posts each unit's outcome to `/agent/reports`. Its state file holds the
//! last applied revision and the reports not yet sent.
//!
//! The mesh needs the host's network, `NET_ADMIN` and `/dev/net/tun`: the
//! installer runs `meridian-node` with all three, and the Docker socket.

mod api;
mod deploy;
mod dns;
mod docker;
mod proxy;
mod reconcile;
mod reports;
mod state;
mod tunnel;
mod volumes;

use std::path::PathBuf;
use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::time::MissedTickBehavior;
use tokio_util::sync::CancellationToken;

use self::reconcile::{Node, PassError};
use self::state::StateError;
use meridian_proto::proxy::DEFAULT_SOCKET;

use crate::docker::{DockerHost, DockerHostError};
use crate::meridian::{self, MeridianError};
use crate::{env_or, mesh};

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
    /// `MERIDIAN_PROXY_SOCKET`, else the proxy's own default: its control
    /// socket, in the volume meridian-node shares with it.
    pub proxy_socket: PathBuf,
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
        let docker = DockerHost::from_env()?;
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
            proxy_socket: env_or("MERIDIAN_PROXY_SOCKET", DEFAULT_SOCKET).into(),
            cloudflared_image: env_or("MERIDIAN_CLOUDFLARED_IMAGE", tunnel::DEFAULT_IMAGE),
            hostname: hostname(),
        })
    }
}

/// Why `meridian-node` stopped.
#[derive(Debug, thiserror::Error)]
pub enum NodeError {
    #[error("setting up the Meridian client")]
    Meridian(#[from] MeridianError),
    #[error(transparent)]
    State(#[from] StateError),
}

/// Runs `meridian-node` until `shutdown`: polls, applies and reports every
/// `config.interval`. A failed pass is logged and the next runs on time.
/// Returns an error only for what retrying can't fix. `docker` is the
/// shared connection to the host's Docker.
pub async fn run(
    config: Config,
    docker: bollard::Docker,
    shutdown: CancellationToken,
) -> Result<(), NodeError> {
    let interval = config.interval;
    let mut node = Node::open(config, docker, shutdown.clone()).await?;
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
