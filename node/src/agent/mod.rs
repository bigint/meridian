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

const LIVE_GOODBYE: Duration = Duration::from_secs(2);

pub struct Agent {
    config: Config,
    server: meridian::Config,
    docker: Docker,
}

impl Agent {
    pub fn new(config: Config, server: meridian::Config, docker: bollard::Docker) -> Self {
        Self {
            config,
            server,
            docker: Docker::new(docker),
        }
    }

    pub async fn run(self, shutdown: CancellationToken) -> anyhow::Result<()> {
        let Self {
            config,
            server,
            docker,
        } = self;
        tracing::info!(
            machine_id = config.machine_id,
            hostname = config.hostname,
            "agent starting"
        );

        let hub = StatsHub::new(docker.clone());
        let live = live::start(&config, &server, docker.clone(), hub, shutdown.clone())
            .context("start the live line")?;
        let (collection, collecting) =
            collect::start(&config, &server, docker.clone(), shutdown.clone())
                .await
                .context("start collection")?;

        Reporter::new(config, &server, docker, collection)
            .context("build the HTTP client")?
            .run(shutdown)
            .await;

        // Let the live line say goodbye, but never hold up shutdown.
        let _ = tokio::time::timeout(LIVE_GOODBYE, live).await;
        // Saves the shipped positions.
        collecting.await.context("collection")?;
        tracing::info!("agent stopped");
        Ok(())
    }
}
