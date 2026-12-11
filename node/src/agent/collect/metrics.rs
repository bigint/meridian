use std::collections::HashMap;
use std::time::Duration;

use futures_util::{StreamExt as _, stream};
use meridian_proto::agent::telemetry::{ContainerRow, HostRow, Ids};
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;

use super::shipper::Shipper;
use crate::agent::containers::{classify, label_ids};
use crate::agent::host::HostMetrics;
use crate::docker::{Counters, Engine, State};

const COLLECT_EVERY: Duration = Duration::from_secs(10);
const STATS_AT_ONCE: usize = 8;

pub struct Metrics {
    docker: Engine,
    shipper: Shipper,
    /// Its own, as the live sampler's measures 1-second windows.
    host: HostMetrics,
    prev: HashMap<String, Counters>,
    net: Option<(u64, u64, Instant)>,
    net_warned: bool,
}

impl Metrics {
    pub fn new(docker: Engine, shipper: Shipper) -> Self {
        Self {
            docker,
            shipper,
            host: HostMetrics::new(),
            prev: HashMap::new(),
            net: None,
            net_warned: false,
        }
    }

    pub async fn run(mut self, stop: CancellationToken) {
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
            self.shipper.add_metric(&HostRow {
                ts,
                cpu_cores: host.cpu_cores,
                cores: host.cores,
                mem_used: host.memory_used,
                mem_total: host.memory_total,
                load1: host.load1,
                disk_used: host.disk_used,
                net_rx,
                net_tx,
            });
        }

        let latest = tokio::select! {
            () = stop.cancelled() => return,
            latest = self.sample_containers() => latest,
        };
        let Some(latest) = latest else {
            return;
        };
        self.prev.retain(|id, _| latest.contains_key(id));
        for (id, (ids, cur)) in latest {
            // The first sample is the baseline.
            let Some(prev) = self.prev.insert(id.clone(), cur) else {
                continue;
            };
            let Some(rates) = cur.since(&prev) else {
                continue;
            };
            self.shipper.add_metric(&ContainerRow {
                ts,
                container: id,
                ids,
                cpu_cores: rates.cpu_cores,
                mem_used: rates.memory_used,
                net_rx: per_second(rates.net_rx),
                net_tx: per_second(rates.net_tx),
                disk_read: per_second(rates.disk_read),
                disk_write: per_second(rates.disk_write),
            });
        }
    }

    /// Only a service's containers (not the proxy), with what to file their rows under.
    async fn sample_containers(&self) -> Option<HashMap<String, (Ids, Counters)>> {
        let listed = match self.docker.list_all().await {
            Ok(listed) => listed,
            Err(err) => {
                tracing::warn!(
                    error = report(&err),
                    "collect metrics: cannot list containers"
                );
                return None;
            }
        };
        let containers = listed
            .into_iter()
            .filter(|c| c.state == State::Running && classify(&c.labels).is_some())
            .map(|c| (label_ids(&c.labels), c.id))
            .filter(|(ids, _)| !ids.service.is_nil());
        let docker = &self.docker;
        let samples: Vec<_> = stream::iter(containers)
            .map(|(ids, id)| async move {
                let sample = docker.stats_once(&id).await;
                (id, ids, sample)
            })
            .buffer_unordered(STATS_AT_ONCE)
            .collect()
            .await;
        let mut latest = HashMap::new();
        let mut failed = 0;
        let mut first_error = None;
        for (id, ids, sample) in samples {
            match sample {
                Ok(Some(counters)) => {
                    latest.insert(id, (ids, counters));
                }
                // Stopped or removed since the list.
                Ok(None) => {}
                Err(err) => {
                    failed += 1;
                    first_error.get_or_insert_with(|| report(&err));
                }
            }
        }
        if let Some(first_error) = first_error {
            tracing::warn!(
                containers = failed,
                first_error,
                "collect metrics: cannot read containers' stats"
            );
        }
        Some(latest)
    }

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
}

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
