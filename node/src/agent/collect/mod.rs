//! Telemetry for Meridian's history, with `MERIDIAN_LOGS` on: host and
//! container metrics every 10 seconds, container logs and the proxy's requests.

mod budget;
mod drops;
mod follow;
mod metrics;
mod positions;
mod requests;
mod send;
mod shipper;

use std::collections::BTreeMap;

use meridian_proto::agent::telemetry::{SourceHealth, Table};
use tokio::task::JoinHandle;
use tokio_util::sync::CancellationToken;

use crate::agent::config::Config;
use crate::agent::docker::Docker;
use crate::agent::hub::StatsHub;
use crate::meridian::{self, MeridianError};
use follow::Follower;
use metrics::Metrics;
use positions::Positions;
use send::Sender;
use shipper::Shipper;

/// The handle the snapshot loop holds: how the sources are doing.
#[derive(Debug)]
pub struct Collection {
    shipper: Shipper,
}

impl Collection {
    /// Each table's health, for the snapshot.
    pub async fn health(&self) -> BTreeMap<Table, SourceHealth> {
        self.shipper.health().await
    }
}

/// Starts the shipper, the saved positions and the sources. The task ends
/// once all have stopped after `shutdown`, the positions saved a last time.
pub async fn start(
    config: &Config,
    server: &meridian::Config,
    docker: Docker,
    hub: StatsHub,
    shutdown: CancellationToken,
) -> Result<(Collection, JoinHandle<()>), MeridianError> {
    let sender = Sender::new(config, server)?;
    let positions = Positions::load(&config.state_dir).await;
    let (shipper, shipping) = shipper::shipper(sender, positions.clone(), shutdown.clone());
    let metrics = Metrics::new(docker.clone(), hub, shipper.clone());
    let follower = Follower::new(docker, shipper.clone(), positions.clone());
    let task = tokio::spawn(async move {
        let (metrics, follower, (), ()) = tokio::join!(
            tokio::spawn(metrics.run(shutdown.clone())),
            tokio::spawn(follower.run(shutdown.clone())),
            shipping.run(),
            positions.clone().run(shutdown),
        );
        for source in [metrics, follower] {
            if let Err(err) = source {
                tracing::error!(error = %err, "a collection source panicked");
            }
        }
        // Every batch has stopped, so no taken batch can move a position
        // after this last save.
        positions.save().await;
    });
    tracing::info!("collection started: Meridian keeps this server's history");
    Ok((Collection { shipper }, task))
}
