//! A container's stats samples, reduced to the counters a frame or a row
//! reports, and the rates between two of them.

use bollard::models::ContainerStatsResponse;
use meridian_proto::agent::line::ContainerStats;
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;

/// One sample: gauges as they are, and cumulative totals that become rates
/// once two samples are compared.
#[derive(Debug, Clone, Copy)]
pub struct Counters {
    /// When Docker took the sample.
    pub at: OffsetDateTime,
    pub cpu_ns: u64,
    pub mem_used: u64,
    pub mem_limit: u64,
    pub net_rx: u64,
    pub net_tx: u64,
    pub disk_read: u64,
    pub disk_write: u64,
}

impl Counters {
    /// The counters of one sample; none for one without a time, which a
    /// stopped container sends last.
    pub fn of(sample: ContainerStatsResponse) -> Option<Self> {
        let at = sample
            .read
            .and_then(|read| OffsetDateTime::parse(&read, &Rfc3339).ok())
            .filter(|at| at.year() > 1)?;
        let cpu_ns = sample
            .cpu_stats
            .and_then(|cpu| cpu.cpu_usage)
            .and_then(|usage| usage.total_usage)
            .unwrap_or_default();
        let memory = sample.memory_stats.unwrap_or_default();
        let mut mem_used = memory.usage.unwrap_or_default();
        // What the docker CLI does: page cache the kernel can drop is not
        // in use. cgroup v1 calls it total_inactive_file, v2 inactive_file.
        let stats = memory.stats.unwrap_or_default();
        let inactive = stats
            .get("total_inactive_file")
            .or_else(|| stats.get("inactive_file"));
        if let Some(&inactive) = inactive
            && inactive < mem_used
        {
            mem_used -= inactive;
        }
        let (net_rx, net_tx) =
            sample
                .networks
                .unwrap_or_default()
                .values()
                .fold((0u64, 0u64), |(rx, tx), net| {
                    (
                        rx.saturating_add(net.rx_bytes.unwrap_or_default()),
                        tx.saturating_add(net.tx_bytes.unwrap_or_default()),
                    )
                });
        let (mut disk_read, mut disk_write) = (0u64, 0u64);
        let entries = sample
            .blkio_stats
            .and_then(|blkio| blkio.io_service_bytes_recursive)
            .unwrap_or_default();
        for entry in entries {
            let value = entry.value.unwrap_or_default();
            match entry.op.as_deref() {
                Some(op) if op.eq_ignore_ascii_case("read") => {
                    disk_read = disk_read.saturating_add(value);
                }
                Some(op) if op.eq_ignore_ascii_case("write") => {
                    disk_write = disk_write.saturating_add(value);
                }
                _ => {}
            }
        }
        Some(Self {
            at,
            cpu_ns,
            mem_used,
            mem_limit: memory.limit.unwrap_or_default(),
            net_rx,
            net_tx,
            disk_read,
            disk_write,
        })
    }

    /// The rates from `prev` to `self`; none when the samples are out of
    /// order, as there is no interval.
    #[expect(
        clippy::cast_precision_loss,
        reason = "counter deltas are far below 2^52"
    )]
    pub fn since(&self, prev: &Self) -> Option<Rates> {
        let seconds = (self.at - prev.at).as_seconds_f64();
        if seconds <= 0.0 {
            return None;
        }
        // A counter that went down was reset: the container restarted.
        let rate = |cur: u64, prev: u64| cur.checked_sub(prev).map_or(0.0, |d| d as f64 / seconds);
        Some(Rates {
            cpu_cores: round_to(rate(self.cpu_ns, prev.cpu_ns) / 1e9, 3),
            memory_used: self.mem_used,
            memory_limit: self.mem_limit,
            net_rx: round_to(rate(self.net_rx, prev.net_rx), 1),
            net_tx: round_to(rate(self.net_tx, prev.net_tx), 1),
            disk_read: round_to(rate(self.disk_read, prev.disk_read), 1),
            disk_write: round_to(rate(self.disk_write, prev.disk_write), 1),
        })
    }
}

/// A container between two samples: gauges as the later one has them, and
/// rates in bytes a second.
#[derive(Debug, Clone, Copy)]
pub struct Rates {
    /// CPU in use, in cores.
    pub cpu_cores: f64,
    pub memory_used: u64,
    pub memory_limit: u64,
    pub net_rx: f64,
    pub net_tx: f64,
    pub disk_read: f64,
    pub disk_write: f64,
}

impl Rates {
    /// Container `id`'s entry in a stats frame. The disk rates stay out:
    /// only the history rows carry them.
    pub fn frame(self, id: &str) -> ContainerStats {
        ContainerStats {
            id: id.to_owned(),
            cpu_cores: self.cpu_cores,
            memory_used: self.memory_used,
            memory_limit: self.memory_limit,
            net_rx: self.net_rx,
            net_tx: self.net_tx,
        }
    }
}

/// `v` rounded to `places` decimals.
pub fn round_to(v: f64, places: i32) -> f64 {
    let scale = 10f64.powi(places);
    (v * scale).round() / scale
}
