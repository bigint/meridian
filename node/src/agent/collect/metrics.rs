//! Every 10 seconds, one row for the host and one for each running service
//! container. Rates are over those 10 seconds.

use std::collections::HashMap;
use std::time::Duration;

use meridian_proto::agent::telemetry::{ContainerRow, HostRow, Ids};
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;

use super::shipper::Shipper;
use crate::agent::containers::{label_ids, short};
use crate::agent::docker::{Counters, Docker, DockerError};
use crate::agent::host::HostMetrics;
use crate::agent::hub::StatsHub;

const COLLECT_EVERY: Duration = Duration::from_secs(10);

/// What a container's rows carry beyond its stats, inspected once.
#[derive(Debug, Clone, Copy)]
struct Meta {
    ids: Ids,
    /// Cores; 0 when unlimited.
    cpu_limit: f64,
}

pub struct Metrics {
    docker: Docker,
    hub: StatsHub,
    shipper: Shipper,
    /// Its own: the live sampler's measures 1-second windows.
    host: HostMetrics,
    /// Each container's sample at the last tick.
    prev: HashMap<String, Counters>,
    meta: HashMap<String, Meta>,
    /// The host's network counters at the last reading.
    net: Option<(u64, u64, Instant)>,
    /// An unreadable host network has been logged.
    net_warned: bool,
}

impl Metrics {
    pub fn new(docker: Docker, hub: StatsHub, shipper: Shipper) -> Self {
        Self {
            docker,
            hub,
            shipper,
            host: HostMetrics::new(),
            prev: HashMap::new(),
            meta: HashMap::new(),
            net: None,
            net_warned: false,
        }
    }

    /// Holds the hub's stats streams open and ships a tick's rows every 10
    /// seconds until `stop`.
    pub async fn run(mut self, stop: CancellationToken) {
        let _streams = self.hub.acquire();
        self.host.reset().await;
        self.sample_net().await;
        let mut ticker = tokio::time::interval_at(Instant::now() + COLLECT_EVERY, COLLECT_EVERY);
        ticker.set_missed_tick_behavior(MissedTickBehavior::Skip);
        loop {
            tokio::select! {
                () = stop.cancelled() => return,
                _ = ticker.tick() => self.tick(&stop).await,
            }
        }
    }

    async fn tick(&mut self, stop: &CancellationToken) {
        let ts = OffsetDateTime::now_utc();
        let net = self.sample_net().await;
        if let Some(host) = self.host.sample().await {
            let (net_rx, net_tx) = net.unwrap_or_default();
            // The disk is unknown in pairs only.
            let disk = host.disk_used.zip(host.disk_total);
            self.shipper.add_metric(&HostRow {
                ts,
                cpu_cores: host.cpu_cores,
                cores: host.cores,
                mem_used: host.memory_used,
                mem_total: host.memory_total,
                load1: host.load1,
                disk_used: disk.map(|(used, _)| used),
                disk_total: disk.map(|(_, total)| total),
                net_rx,
                net_tx,
            });
        }

        let now = Instant::now();
        let latest: HashMap<String, Counters> = self
            .hub
            .streams()
            .iter()
            .filter_map(|(id, samples)| Some((id.clone(), samples.borrow().latest(now)?)))
            .collect();
        self.prev.retain(|id, _| latest.contains_key(id));
        self.meta.retain(|id, _| latest.contains_key(id));
        for (id, cur) in latest {
            // The first sample is the baseline.
            let Some(prev) = self.prev.insert(id.clone(), cur) else {
                continue;
            };
            let Some(rates) = cur.since(&prev) else {
                continue;
            };
            let meta = tokio::select! {
                () = stop.cancelled() => return,
                meta = self.meta_for(&id) => meta,
            };
            // Not a service's container (the proxy): no row to file it under.
            let Some(meta) = meta.filter(|meta| !meta.ids.service.is_nil()) else {
                continue;
            };
            self.shipper.add_metric(&ContainerRow {
                ts,
                container: id,
                ids: meta.ids,
                cpu_cores: rates.cpu_cores,
                cpu_limit: meta.cpu_limit,
                mem_used: rates.memory_used,
                mem_limit: rates.memory_limit,
                net_rx: per_second(rates.net_rx),
                net_tx: per_second(rates.net_tx),
                disk_read: per_second(rates.disk_read),
                disk_write: per_second(rates.disk_write),
            });
        }
    }

    /// Reads the host's network counters and returns the rates since the
    /// last reading; none without a baseline or after a failed read.
    #[expect(
        clippy::cast_precision_loss,
        reason = "counter deltas over 10 seconds are far below 2^52"
    )]
    async fn sample_net(&mut self) -> Option<(u64, u64)> {
        let (rx, tx) = match self.host.read_net().await {
            Ok(counters) => counters,
            Err(err) => {
                if !self.net_warned {
                    tracing::warn!(
                        error = report(&err),
                        "collect metrics: cannot read the host's network counters; host net_rx and net_tx are sent as 0"
                    );
                    self.net_warned = true;
                }
                self.net = None;
                return None;
            }
        };
        let now = Instant::now();
        let (prev_rx, prev_tx, prev_at) = self.net.replace((rx, tx, now))?;
        let seconds = now.duration_since(prev_at).as_secs_f64();
        if seconds <= 0.0 {
            return None;
        }
        // A counter that went down was reset.
        let rate = |cur: u64, prev: u64| {
            cur.checked_sub(prev)
                .map_or(0, |d| per_second(d as f64 / seconds))
        };
        Some((rate(rx, prev_rx), rate(tx, prev_tx)))
    }

    /// Container `id`'s ids and CPU limit, inspected once and kept.
    async fn meta_for(&mut self, id: &str) -> Option<Meta> {
        if let Some(meta) = self.meta.get(id) {
            return Some(*meta);
        }
        match self.docker.inspect(id).await {
            Ok(inspected) => {
                let meta = Meta {
                    ids: label_ids(&inspected.labels),
                    cpu_limit: inspected.cpu_limit(),
                };
                self.meta.insert(id.to_owned(), meta);
                Some(meta)
            }
            Err(DockerError::NotFound) => None,
            Err(err) => {
                tracing::warn!(
                    container = short(id),
                    error = report(&err),
                    "collect metrics: cannot inspect a container"
                );
                None
            }
        }
    }
}

/// A rate rounded to whole bytes a second, the columns' type.
#[expect(
    clippy::cast_possible_truncation,
    clippy::cast_sign_loss,
    reason = "a finite, positive rate far below 2^64"
)]
fn per_second(rate: f64) -> u64 {
    if rate > 0.0 && rate.is_finite() {
        rate.round() as u64
    } else {
        0
    }
}
