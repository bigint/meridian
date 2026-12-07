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
use crate::meridian::{self, MeridianError};
use follow::Follower;
use metrics::Metrics;
use positions::Positions;
use send::Sender;
use shipper::Shipper;

#[derive(Debug)]
pub struct Collection {
    shipper: Shipper,
}

impl Collection {
    pub async fn health(&self) -> BTreeMap<Table, SourceHealth> {
        self.shipper.health().await
    }
}

pub async fn start(
    config: &Config,
    server: &meridian::Config,
    docker: Docker,
    shutdown: CancellationToken,
) -> Result<(Collection, JoinHandle<()>), MeridianError> {
    let sender = Sender::new(config, server)?;
    let positions = Positions::load().await;
    let (shipper, shipping) = shipper::shipper(sender, positions.clone(), shutdown.clone());
    let metrics = Metrics::new(docker.clone(), shipper.clone());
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
        // Every batch has stopped, so no taken batch can move a position after this last save.
        positions.save().await;
    });
    tracing::info!("collection started: Meridian keeps this server's history");
    Ok((Collection { shipper }, task))
}
