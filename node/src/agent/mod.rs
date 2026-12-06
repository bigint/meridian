//! The agent: meridian-node's read-only observer, running on every server
//! beside the rest of meridian-node. It lists the server's Meridian
//! containers through the Docker API and posts a snapshot of them to
//! Meridian on a jittered interval. While someone has the server's page
//! open it streams live stats over an outbound WebSocket, and with
//! container logs on, the logs someone is reading. With container logs on,
//! and while Meridian asks, it also ships metrics, logs and requests for
//! Meridian's history.
//!
//! `meridian-node run` runs it with the rest, container logs on;
//! `meridian-node agent` runs it alone, container logs off, for a server
//! watched with an agent token but not joined.

mod collect;
mod config;
mod containers;
mod docker;
mod host;
mod hub;
mod live;
mod reporter;
mod snapshot;

use std::time::Duration;

use anyhow::Context as _;
use tokio_util::sync::CancellationToken;

pub use self::config::Config;
use self::docker::Docker;
use self::hub::StatsHub;
use self::reporter::Reporter;
use crate::meridian;

/// The live line may take this long to say goodbye; shutdown never waits
/// longer for it.
const LIVE_GOODBYE: Duration = Duration::from_secs(2);

/// The agent, ready to run.
pub struct Agent {
    config: Config,
    server: meridian::Config,
    docker: Docker,
}

impl Agent {
    /// The agent with its own settings, Meridian's, and the connection to
    /// Docker it shares with the rest of meridian-node.
    pub fn new(config: Config, server: meridian::Config, docker: bollard::Docker) -> Self {
        Self {
            config,
            server,
            docker: Docker::new(docker),
        }
    }

    /// Reports, streams and collects until `shutdown`.
    pub async fn run(self, shutdown: CancellationToken) -> anyhow::Result<()> {
        let Self {
            config,
            server,
            docker,
        } = self;
        tracing::info!(
            machine_id = config.machine_id,
            hostname = config.hostname,
            logs = config.logs,
            "agent starting"
        );

        let hub = StatsHub::new(docker.clone());
        let live = live::start(
            &config,
            &server,
            docker.clone(),
            hub.clone(),
            shutdown.clone(),
        )
        .context("start the live line")?;
        let (collection, collecting) = if config.logs {
            let (collection, task) =
                collect::start(&config, &server, docker.clone(), hub, shutdown.clone())
                    .await
                    .context("start collection")?;
            (Some(collection), Some(task))
        } else {
            (None, None)
        };

        Reporter::new(config, &server, docker, collection)
            .context("build the HTTP client")?
            .run(shutdown)
            .await;

        // Let the live line say goodbye, but never hold up shutdown.
        let _ = tokio::time::timeout(LIVE_GOODBYE, live).await;
        if let Some(collecting) = collecting {
            // Saves the shipped positions.
            collecting.await.context("collection")?;
        }
        tracing::info!("agent stopped");
        Ok(())
    }
}
