mod api;
mod control;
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
use meridian_proto::tls::TlsError;
use tokio::time::MissedTickBehavior;
use tokio_util::sync::CancellationToken;

use self::control::Control;
use self::reconcile::{Node, PassError};
use self::state::StateError;

use crate::env_or;
use crate::meridian::{self, MeridianError};

const INTERVAL: Duration = Duration::from_secs(5);
const STATE_PATH: &str = "/var/lib/meridian-node/state.json";
pub const PROXY_REPO: &str = "ghcr.io/bigint/meridian-proxy";
pub const NODE_REPO: &str = "ghcr.io/bigint/meridian-node";
const HOST_HOSTNAME_FILE: &str = "/host/etc/hostname";
const KERNEL_HOSTNAME_FILE: &str = "/proc/sys/kernel/hostname";

pub fn user_agent() -> String {
    format!("meridian-node/{}", crate::version())
}

#[derive(Debug)]
pub struct Config {
    pub meridian: meridian::Config,
    pub proxy_image: String,
    pub node_image: String,
    pub hostname: String,
    /// The private network's interface; none for a server alone.
    pub private_interface: Option<String>,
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
            private_interface: std::env::var("MERIDIAN_PRIVATE_INTERFACE")
                .ok()
                .map(|name| name.trim().to_owned())
                .filter(|name| !name.is_empty()),
        })
    }
}

#[derive(Debug, thiserror::Error)]
pub enum NodeError {
    #[error("setting up the Meridian client")]
    Meridian(#[from] MeridianError),
    #[error(transparent)]
    State(#[from] StateError),
    #[error("TLS for the control socket")]
    Tls(#[from] TlsError),
}

pub async fn dns(shutdown: CancellationToken) {
    dns::run(shutdown).await;
}

pub async fn run(
    config: Config,
    docker: bollard::Docker,
    shutdown: CancellationToken,
) -> Result<(), NodeError> {
    let (control, mut latest) = Control::new(&config.meridian)?;
    let mut node = Node::open(config, docker, shutdown.clone()).await?;
    node.start().await;
    tokio::spawn(control.run(shutdown.clone()));
    tokio::spawn(reconcile::watch(
        node.engine.clone(),
        node.firewall.clone(),
        shutdown.clone(),
    ));

    // A pass runs every few seconds to keep things as they should be, and at once when the state moves.
    let mut ticks = tokio::time::interval(INTERVAL);
    ticks.set_missed_tick_behavior(MissedTickBehavior::Delay);
    loop {
        tokio::select! {
            () = shutdown.cancelled() => return Ok(()),
            _ = ticks.tick() => {}
            moved = latest.changed() => {
                if moved.is_err() {
                    return Ok(());
                }
                ticks.reset();
            }
        }
        let desired = latest.borrow_and_update().clone();
        match node.pass(desired).await {
            Ok(()) | Err(PassError::Cancelled) => {}
            Err(err) => tracing::warn!("pass: {}", report(&err)),
        }
    }
}

fn hostname() -> String {
    [HOST_HOSTNAME_FILE, KERNEL_HOSTNAME_FILE]
        .into_iter()
        .filter_map(|path| std::fs::read_to_string(path).ok())
        .map(|name| name.trim().to_owned())
        .find(|name| !name.is_empty())
        .unwrap_or_else(|| "unknown".to_owned())
}
