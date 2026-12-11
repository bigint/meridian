mod collect;
mod config;
mod containers;
mod host;
mod hub;
mod live;
mod reporter;
mod snapshot;

use std::time::Duration;

use anyhow::Context as _;
use tokio_util::sync::CancellationToken;

pub use self::config::Config;
pub use self::containers::is_container_id;
use self::hub::StatsHub;
pub use self::live::{Leases, LineEnd, TailRequest, line};
use self::reporter::Reporter;
use crate::docker::Engine;
use crate::meridian;

const LIVE_GOODBYE: Duration = Duration::from_secs(2);
/// Bounds a call to Docker, and the start of a stream.
const DOCKER_TIMEOUT: Duration = Duration::from_secs(10);

pub struct Agent {
    config: Config,
    server: meridian::Config,
    docker: Engine,
    leases: Leases,
}

impl Agent {
    /// The link to Meridian carries the live line: `leases` is this side of it.
    pub fn new(config: Config, server: meridian::Config, docker: &Engine, leases: Leases) -> Self {
        Self {
            config,
            server,
            docker: docker.with_timeout(DOCKER_TIMEOUT),
            leases,
        }
    }

    pub async fn run(self, shutdown: CancellationToken) -> anyhow::Result<()> {
        let Self {
            config,
            server,
            docker,
            leases,
        } = self;
        tracing::info!(
            machine_id = config.machine_id,
            hostname = config.hostname,
            "agent starting"
        );

        let hub = StatsHub::new(docker.clone());
        let live = live::start(leases, docker.clone(), hub, shutdown.clone());
        let (collection, collecting) =
            collect::start(&config, &server, docker.clone(), shutdown.clone())
                .await
                .context("start collection")?;

        Reporter::new(config, &server, docker, collection)
            .context("build the HTTP client")?
            .run(shutdown)
            .await;

        // Let the sampler and tails stop, but never hold up shutdown.
        let _ = tokio::time::timeout(LIVE_GOODBYE, live).await;
        // Saves the shipped positions.
        collecting.await.context("collection")?;
        tracing::info!("agent stopped");
        Ok(())
    }
}
