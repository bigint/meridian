//! The live path: the line into Meridian, the stats sampler and the log
//! tailer, beside the snapshot loop, which they never touch.

mod batcher;
mod lease;
mod line;
mod outbox;
mod pacer;
mod sampler;
mod tail;
mod tailer;

use meridian_proto::tls::TlsError;
use tokio::task::JoinHandle;
use tokio_util::sync::CancellationToken;

use crate::agent::config::Config;
use crate::agent::containers::own_container_id;
use crate::agent::docker::Docker;
use crate::agent::hub::StatsHub;
use line::Line;
use sampler::Sampler;
use tailer::Tailer;

pub use batcher::LINE_OVERHEAD;

/// Starts the line, the sampler and the tailer. The task ends once all
/// three have stopped after `shutdown`.
pub fn start(
    config: &Config,
    server: &crate::meridian::Config,
    docker: Docker,
    hub: StatsHub,
    shutdown: CancellationToken,
) -> Result<JoinHandle<()>, TlsError> {
    let (line, leases) = Line::new(config, server)?;
    let sampler = Sampler::new(hub, leases.outbox.clone());
    let tailer = Tailer::new(docker, leases.outbox, config.logs, own_container_id());
    Ok(tokio::spawn(async move {
        tokio::join!(
            line.run(shutdown.clone()),
            sampler.run(leases.watches, shutdown.clone()),
            tailer.run(leases.tails, shutdown),
        );
    }))
}
