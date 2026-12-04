//! A stats frame a second while somebody watches. A watch that makes the
//! sampler live takes hold of the stats hub's streams; when the lease
//! lapses it lets them go.

use std::time::Duration;

use meridian_proto::agent::line::{AgentFrame, StatsFrame};
use tokio::sync::mpsc;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;

use super::lease::Lease;
use super::outbox::Outbox;
use crate::agent::host::HostMetrics;
use crate::agent::hub::{HubLease, StatsHub};

const FRAME_EVERY: Duration = Duration::from_secs(1);

pub struct Sampler {
    hub: StatsHub,
    outbox: Outbox,
    /// Its own: the collector's measures 10-second windows.
    host: HostMetrics,
    lease: Lease,
    /// Held while somebody watches.
    streams: Option<HubLease>,
}

impl Sampler {
    pub fn new(hub: StatsHub, outbox: Outbox) -> Self {
        Self {
            hub,
            outbox,
            host: HostMetrics::new(),
            lease: Lease::default(),
            streams: None,
        }
    }

    /// Takes watch leases from `watches` and sends a frame a second while
    /// one lasts, until `shutdown`.
    pub async fn run(mut self, mut watches: mpsc::Receiver<u32>, shutdown: CancellationToken) {
        let mut ticker = tokio::time::interval_at(Instant::now() + FRAME_EVERY, FRAME_EVERY);
        ticker.set_missed_tick_behavior(MissedTickBehavior::Skip);
        loop {
            tokio::select! {
                () = shutdown.cancelled() => return,
                Some(seconds) = watches.recv() => {
                    self.lease.watch(seconds);
                    if self.streams.is_none() && self.lease.live() {
                        self.host.reset().await;
                        self.streams = Some(self.hub.acquire());
                    }
                }
                _ = ticker.tick() => {
                    if !self.lease.live() {
                        self.streams = None;
                    }
                    if self.streams.is_some() {
                        self.send_frame().await;
                    }
                }
            }
        }
    }

    /// This second's frame: the host, and every stream with two fresh
    /// samples to compare.
    async fn send_frame(&mut self) {
        let host = self.host.sample().await;
        let now = Instant::now();
        let mut containers: Vec<_> = self
            .hub
            .streams()
            .iter()
            .filter_map(|(id, samples)| samples.borrow().frame(id, now))
            .collect();
        containers.sort_by(|a, b| a.id.cmp(&b.id));
        self.outbox
            .send(&AgentFrame::Stats(StatsFrame { host, containers }))
            .await;
    }
}
