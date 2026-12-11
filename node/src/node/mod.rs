mod api;
mod deploy;
mod dns;
mod moves;
mod proxy;
mod reconcile;
mod reports;
mod revive;
mod state;
mod sweep;
mod tunnel;
mod volume_sizes;
mod volumes;

use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::time::MissedTickBehavior;
use tokio_util::sync::CancellationToken;

use self::reconcile::{Node, PassError};
use self::state::StateError;

use crate::docker::Engine;
use crate::env_set;
use crate::link::Latest;
use crate::meridian::{self, MeridianError};

const INTERVAL: Duration = Duration::from_secs(5);
const STATE_PATH: &str = "/var/lib/meridian-node/state.json";

pub fn user_agent() -> String {
    format!("meridian-node/{}", crate::version())
}

#[derive(Debug)]
pub struct Config {
    pub meridian: meridian::Config,
    pub proxy_image: String,
    pub node_image: String,
    /// The private network's interface; none for a server alone.
    pub private_interface: Option<String>,
}

#[derive(Debug, thiserror::Error)]
pub enum ConfigError {
    #[error(transparent)]
    Meridian(#[from] meridian::ConfigError),
    #[error("{0} is required")]
    Required(&'static str),
    #[error("MERIDIAN_PRIVATE_INTERFACE {0:?} is not a network interface's name")]
    Interface(String),
}

impl Config {
    pub fn from_env() -> Result<Self, ConfigError> {
        let required = |name| env_set(name).ok_or(ConfigError::Required(name));
        let private_interface = env_set("MERIDIAN_PRIVATE_INTERFACE")
            .map(|name| name.trim().to_owned())
            .filter(|name| !name.is_empty());
        // It goes into firewall rules.
        if let Some(name) = private_interface.as_ref().filter(|name| !interface(name)) {
            return Err(ConfigError::Interface(name.clone()));
        }
        Ok(Self {
            meridian: meridian::Config::from_env()?,
            proxy_image: required("MERIDIAN_PROXY_IMAGE")?,
            node_image: required("MERIDIAN_NODE_IMAGE")?,
            private_interface,
        })
    }
}

/// A network card's name, as Linux takes one.
fn interface(name: &str) -> bool {
    (1..16).contains(&name.len())
        && name
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.'))
        && name != "."
        && name != ".."
}

#[derive(Debug, thiserror::Error)]
pub enum NodeError {
    #[error("setting up the Meridian client")]
    Meridian(#[from] MeridianError),
    #[error(transparent)]
    State(#[from] StateError),
}

pub async fn dns(shutdown: CancellationToken) {
    dns::run(shutdown).await;
}

/// `latest` is the desired state as the link last had it.
pub async fn run(
    config: Config,
    docker: Engine,
    mut latest: Latest,
    shutdown: CancellationToken,
) -> Result<(), NodeError> {
    let mut node = Node::open(config, docker, shutdown.clone()).await?;
    node.start().await;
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
        match node.pass(desired.clone()).await {
            Ok(()) | Err(PassError::Cancelled) => {}
            Err(err) => {
                tracing::warn!("pass: {}", report(&err));
                if let Some(desired) = &desired {
                    node.fail_waiting(desired, &err).await;
                }
            }
        }
    }
}
