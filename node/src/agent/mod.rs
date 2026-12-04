//! The agent: meridian-node's read-only observer, running on every server
//! beside the rest of meridian-node. It lists the server's Meridian
//! containers through the Docker API and posts a snapshot of them to
//! Meridian on a jittered interval. While someone has the server's page
//! open it streams live stats over an outbound WebSocket, and with
//! `MERIDIAN_LOGS` on, the logs someone is reading. With `MERIDIAN_LOGS` on,
//! and while Meridian asks, it also ships metrics, logs and requests for
//! Meridian's history.
//!
//! `meridian-node run` runs it with the rest; `meridian-node agent` runs it
//! alone, for a server watched with an agent token but not joined.

mod backoff;
mod collect;
mod config;
mod containers;
mod docker;
mod host;
mod http;
mod hub;
mod live;
mod reporter;
mod snapshot;

use std::io::{self, Write as _};
use std::time::Duration;

use anyhow::Context as _;
use tokio_util::sync::CancellationToken;

pub use self::config::{Config, ConfigError};
use self::docker::{ConnectError, Docker};
use self::hub::StatsHub;
use self::reporter::Reporter;
use crate::report::report;

/// The live line may take this long to say goodbye; shutdown never waits
/// longer for it.
const LIVE_GOODBYE: Duration = Duration::from_secs(2);

/// The agent's settings were wrong: a usage error.
#[derive(Debug, thiserror::Error)]
pub enum SetupError {
    #[error(transparent)]
    Config(#[from] ConfigError),
    #[error("invalid DOCKER_HOST")]
    Docker(#[from] ConnectError),
}

/// The agent, set up from the environment and ready to run.
pub struct Agent {
    config: Config,
    docker: Docker,
}

impl Agent {
    /// Reads the environment. `require_server` asks for Meridian's URL and
    /// token, which [`Agent::print`] does without.
    pub fn from_env(require_server: bool) -> Result<Self, SetupError> {
        let config = Config::from_env(require_server)?;
        let docker = Docker::connect(&config.docker_host)?;
        Ok(Self { config, docker })
    }

    /// Whether the token and every report would cross the network in the
    /// clear.
    pub fn is_plain_http(&self) -> bool {
        self.config.is_plain_http()
    }

    /// Takes one snapshot and writes it to stdout, posting nothing.
    pub async fn print(self) -> anyhow::Result<()> {
        let reporter =
            Reporter::new(self.config, self.docker, None).context("build the HTTP client")?;
        let mut body = reporter
            .snapshot()
            .await
            .map_err(|err| anyhow::anyhow!("snapshot failed: {}", report(&err)))?;
        body.push(b'\n');
        io::stdout()
            .write_all(&body)
            .context("write the snapshot")?;
        Ok(())
    }

    /// Reports, streams and collects until `shutdown`.
    pub async fn run(self, shutdown: CancellationToken) -> anyhow::Result<()> {
        let Self { config, docker } = self;
        tracing::info!(
            interval = meridian_proto::duration::format_duration(config.interval),
            machine_id = config.machine_id,
            hostname = config.hostname,
            live = config.live,
            logs = config.logs,
            "agent starting"
        );

        let hub = StatsHub::new(docker.clone());
        let live = if config.live {
            Some(
                live::start(&config, docker.clone(), hub.clone(), shutdown.clone())
                    .context("start the live line")?,
            )
        } else {
            if config.logs {
                tracing::warn!(
                    "MERIDIAN_LOGS is on but MERIDIAN_LIVE is off: live log tailing rides the live line, so it is off; logs are still collected for history"
                );
            }
            None
        };
        let (collection, collecting) = if config.logs {
            let (collection, task) = collect::start(&config, docker.clone(), hub, shutdown.clone())
                .await
                .context("start collection")?;
            (Some(collection), Some(task))
        } else {
            (None, None)
        };

        Reporter::new(config, docker, collection)
            .context("build the HTTP client")?
            .run(shutdown)
            .await;

        if let Some(live) = live {
            // Let the live line say goodbye, but never hold up shutdown.
            let _ = tokio::time::timeout(LIVE_GOODBYE, live).await;
        }
        if let Some(collecting) = collecting {
            // Saves the shipped positions.
            collecting.await.context("collection")?;
        }
        tracing::info!("agent stopped");
        Ok(())
    }
}
