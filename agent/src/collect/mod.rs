//! Telemetry for Meridian's history, with `MERIDIAN_LOGS` on: host and
//! container metrics every 10 seconds, container logs and Torii's requests,
//! all while Meridian asks for them. Its answer to each snapshot says
//! whether to collect, and a 409 from `/agent/telemetry` stops collection
//! until a snapshot asks again.

mod budget;
mod drops;
mod follow;
mod metrics;
mod positions;
mod requests;
mod send;
mod shipper;

use std::collections::BTreeMap;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};

use meridian_proto::agent::telemetry::{SourceHealth, Table};
use tokio::sync::watch;
use tokio::task::JoinHandle;
use tokio_util::sync::CancellationToken;

use crate::config::Config;
use crate::docker::Docker;
use crate::http::ClientError;
use crate::hub::StatsHub;
use follow::Follower;
use metrics::Metrics;
use positions::Positions;
use send::Sender;
use shipper::Shipper;

/// The handle the snapshot loop holds: it passes on Meridian's wish and
/// reports how the sources are doing.
#[derive(Debug)]
pub struct Collection {
    /// Whether Meridian wants collection; the shipper writes false on a 409.
    wish: watch::Sender<bool>,
    /// The sources are running.
    on: Arc<AtomicBool>,
    shipper: Shipper,
}

impl Collection {
    /// Records Meridian's latest wish; the collection acts on it.
    pub fn want(&self, collect: bool) {
        self.wish.send_replace(collect);
    }

    /// Whether the sources are running, so the snapshot says how they do.
    pub fn collecting(&self) -> bool {
        self.on.load(Ordering::Relaxed)
    }

    /// Each table's health, for the snapshot.
    pub async fn health(&self) -> BTreeMap<Table, SourceHealth> {
        self.shipper.health().await
    }
}

/// What starts and stops the sources.
struct Sources {
    docker: Docker,
    hub: StatsHub,
    shipper: Shipper,
    positions: Positions,
    on: Arc<AtomicBool>,
}

/// Running sources and what stops them.
struct Running {
    stop: CancellationToken,
    tasks: [JoinHandle<()>; 2],
}

impl Sources {
    /// Waits for Meridian's wishes and starts or stops the sources on each,
    /// until `shutdown`.
    async fn supervise(self, mut wish: watch::Receiver<bool>, shutdown: CancellationToken) {
        let mut running = None;
        loop {
            tokio::select! {
                () = shutdown.cancelled() => break,
                changed = wish.changed() => if changed.is_err() { break },
            }
            let want = *wish.borrow_and_update();
            running = match (want, running) {
                (true, None) => {
                    let started = self.start(&shutdown);
                    tracing::info!("collection started: Meridian keeps this server's history");
                    Some(started)
                }
                (false, Some(started)) => {
                    self.stop(started).await;
                    tracing::info!("collection stopped: Meridian's history is off");
                    None
                }
                (_, running) => running,
            };
        }
        if let Some(started) = running {
            self.stop(started).await;
        }
    }

    fn start(&self, shutdown: &CancellationToken) -> Running {
        let stop = shutdown.child_token();
        self.shipper.resume();
        self.on.store(true, Ordering::Relaxed);
        let metrics = Metrics::new(self.docker.clone(), self.hub.clone(), self.shipper.clone());
        let follower = Follower::new(
            self.docker.clone(),
            self.shipper.clone(),
            self.positions.clone(),
        );
        Running {
            tasks: [
                tokio::spawn(metrics.run(stop.clone())),
                tokio::spawn(follower.run(stop.clone())),
            ],
            stop,
        }
    }

    async fn stop(&self, running: Running) {
        running.stop.cancel();
        // Empties the queues, and lets sources waiting to add a row go.
        self.shipper.pause();
        for task in running.tasks {
            if let Err(err) = task.await {
                tracing::error!(error = %err, "a collection source panicked");
            }
        }
        self.on.store(false, Ordering::Relaxed);
    }
}

/// Starts the shipper, the saved positions and the collection, which waits
/// for Meridian to ask before it collects anything. The task ends once all
/// have stopped after `shutdown`, the positions saved a last time.
pub async fn start(
    config: &Config,
    docker: Docker,
    hub: StatsHub,
    shutdown: CancellationToken,
) -> Result<(Collection, JoinHandle<()>), ClientError> {
    let sender = Sender::new(config)?;
    let positions = Positions::load(&config.state_dir).await;
    let wish = watch::Sender::new(false);
    let (shipper, shipping) =
        shipper::shipper(sender, positions.clone(), wish.clone(), shutdown.clone());
    let on = Arc::new(AtomicBool::new(false));
    let sources = Sources {
        docker,
        hub,
        shipper: shipper.clone(),
        positions: positions.clone(),
        on: Arc::clone(&on),
    };
    let wishes = wish.subscribe();
    let task = tokio::spawn(async move {
        tokio::join!(
            shipping.run(),
            positions.clone().run(shutdown.clone()),
            sources.supervise(wishes, shutdown),
        );
        // Every batch has stopped, so no taken batch can move a position
        // after this last save.
        positions.save().await;
    });
    Ok((Collection { wish, on, shipper }, task))
}
