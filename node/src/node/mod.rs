//! `meridian-node` keeps this server's containers as Meridian wants them: it
//! polls `/agent/desired` every [`INTERVAL`] with the last revision as its
//! ETag, keeps its firewall, deploys each changed unit beside the
//! old container (after it, for a unit with a volume) and switches the
//! proxy to it once healthy, removes what
//! Meridian no longer wants, keeps the proxy and the cloudflared connector
//! running, keeps the private DNS that answers its containers with
//! services' private names running in a container of its own, and
//! posts each unit's outcome to `/agent/reports`. Once a day it deletes the
//! untagged images nothing uses. A service with a volume
//! moving to another node takes its data along, through Meridian. Its state file holds the
//! last applied revision and the reports not yet sent.
//!
//! The firewall needs the host's network and `NET_ADMIN`, and the reports
//! Tailscale's socket: the installer runs `meridian-node` with all three,
//! and the Docker socket.

mod api;
mod deploy;
mod dns;
mod docker;
mod moves;
mod proxy;
mod reconcile;
mod reports;
mod revive;
mod state;
mod sweep;
mod tunnel;
mod volumes;

use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::time::MissedTickBehavior;
use tokio_util::sync::CancellationToken;

use self::reconcile::{Node, PassError};
use self::state::StateError;

use crate::env_or;
use crate::meridian::{self, MeridianError};

/// How often meridian-node polls Meridian.
const INTERVAL: Duration = Duration::from_secs(5);
const STATE_PATH: &str = "/var/lib/meridian-node/state.json";
/// The proxy's image without a tag; a release runs the proxy of its own version.
pub const PROXY_REPO: &str = "ghcr.io/bigint/meridian-proxy";
/// meridian-node's own image without a tag, which the private DNS runs.
pub const NODE_REPO: &str = "ghcr.io/bigint/meridian-node";
/// The host's name when meridian-node runs in a container, as the installer mounts it.
const HOST_HOSTNAME_FILE: &str = "/host/etc/hostname";
/// The kernel's own hostname, which is what `uname` says.
const KERNEL_HOSTNAME_FILE: &str = "/proc/sys/kernel/hostname";

/// The User-Agent of a node's requests.
pub fn user_agent() -> String {
    format!("meridian-node/{}", crate::version())
}

/// What `meridian-node` needs, from the environment.
#[derive(Debug)]
pub struct Config {
    pub meridian: meridian::Config,
    /// `MERIDIAN_PROXY_IMAGE`, else the proxy of this release.
    pub proxy_image: String,
    /// `MERIDIAN_NODE_IMAGE`, the image meridian-node runs from, else this
    /// release's: the private DNS runs it too.
    pub node_image: String,
    /// The host's name, which names this node in its lock.
    pub hostname: String,
}

impl Config {
    pub fn from_env() -> Result<Self, meridian::ConfigError> {
        Ok(Self {
            meridian: meridian::Config::from_env()?,
            proxy_image: env_or(
                "MERIDIAN_PROXY_IMAGE",
                &format!("{PROXY_REPO}:{}", crate::version()),
            ),
            node_image: env_or(
                "MERIDIAN_NODE_IMAGE",
                &format!("{NODE_REPO}:{}", crate::version()),
            ),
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

/// Runs the private DNS, `meridian-node dns`, until `shutdown`.
pub async fn dns(shutdown: CancellationToken) {
    dns::run(shutdown).await;
}

/// Runs `meridian-node` until `shutdown`: polls, applies and reports every
/// [`INTERVAL`]. A failed pass is logged and the next runs on time.
/// Returns an error only for what retrying can't fix. `docker` is the
/// shared connection to the host's Docker.
pub async fn run(
    config: Config,
    docker: bollard::Docker,
    shutdown: CancellationToken,
) -> Result<(), NodeError> {
    let mut node = Node::open(config, docker, shutdown.clone()).await?;
    node.start().await;

    let mut ticks = tokio::time::interval(INTERVAL);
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
