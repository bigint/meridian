//! The agent's live line: stats and log tails while someone watches. The link to Meridian
//! carries it; this side samples and tails, and hands what it has to the link's end.

mod batcher;
mod lease;
mod outbox;
mod sampler;
mod tail;
mod tailer;

use tokio::sync::{mpsc, watch};
use tokio::task::JoinHandle;
use tokio_util::sync::CancellationToken;

use crate::agent::docker::Docker;
use crate::agent::hub::StatsHub;
use outbox::Outbox;
use sampler::Sampler;
use tailer::Tailer;

/// Past this, leases are dropped; the next renewal does the job.
const WATCHES_WAITING: usize = 8;
const TAILS_WAITING: usize = 32;
const FRAMES_WAITING: usize = 64;

#[derive(Debug)]
pub struct TailRequest {
    pub container: String,
    pub seconds: u32,
    pub backlog: u32,
}

/// The link's end of the live line.
pub struct LineEnd {
    /// Whether Meridian took the hello; frames wait for it.
    pub ready: watch::Sender<bool>,
    /// Encoded, ready to send.
    pub frames: mpsc::Receiver<String>,
    pub watches: mpsc::Sender<u32>,
    pub tails: mpsc::Sender<TailRequest>,
}

/// The sampler's and tailer's end.
pub struct Leases {
    outbox: Outbox,
    watches: mpsc::Receiver<u32>,
    tails: mpsc::Receiver<TailRequest>,
}

pub fn line() -> (LineEnd, Leases) {
    let (ready, ready_rx) = watch::channel(false);
    let (frames_tx, frames) = mpsc::channel(FRAMES_WAITING);
    let (watches, watches_rx) = mpsc::channel(WATCHES_WAITING);
    let (tails, tails_rx) = mpsc::channel(TAILS_WAITING);
    let end = LineEnd {
        ready,
        frames,
        watches,
        tails,
    };
    let leases = Leases {
        outbox: Outbox::new(ready_rx, frames_tx),
        watches: watches_rx,
        tails: tails_rx,
    };
    (end, leases)
}

pub fn start(
    leases: Leases,
    docker: Docker,
    hub: StatsHub,
    shutdown: CancellationToken,
) -> JoinHandle<()> {
    let sampler = Sampler::new(hub, leases.outbox.clone());
    let tailer = Tailer::new(docker, leases.outbox);
    tokio::spawn(async move {
        tokio::join!(
            sampler.run(leases.watches, shutdown.clone()),
            tailer.run(leases.tails, shutdown),
        );
    })
}
