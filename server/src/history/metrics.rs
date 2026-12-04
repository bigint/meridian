//! The metrics a chart can draw, and how each is read from each table: what
//! one entity's rows aggregate to, how the entities combine, and how request
//! groups are ranked for the top ten.

use crate::api::model::{HistoryUnit, SeriesBy};
use crate::clickhouse::{
    TABLE_CONTAINER_METRICS, TABLE_CONTAINER_METRICS_1M, TABLE_HOST_METRICS, TABLE_HOST_METRICS_1M,
    TABLE_HTTP, TABLE_HTTP_1M,
};

use super::ranges::Scope;

/// What a table's rows are about: a host, a container, or a request.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Family {
    Host,
    Container,
    Http,
}

impl Family {
    pub fn of(table: &str) -> Self {
        match table {
            TABLE_HOST_METRICS | TABLE_HOST_METRICS_1M => Self::Host,
            TABLE_CONTAINER_METRICS | TABLE_CONTAINER_METRICS_1M => Self::Container,
            _ => Self::Http,
        }
    }

    /// What one row is about. Host and container values are averaged over
    /// each entity in a minute, the entities summed per minute, and the sums
    /// averaged over the step: a fleet's CPU is its hosts' CPU added up, and
    /// a replica that lived for part of a step counts only for the minutes
    /// it lived.
    pub fn entity(self) -> &'static str {
        match self {
            Self::Host => "server_id",
            Self::Container => "concat(toString(server_id), '/', replica)",
            Self::Http => "0",
        }
    }
}

/// The expression a table's rows are grouped on for `by`, if it has one.
pub fn group(table: &str, by: SeriesBy) -> Option<&'static str> {
    let expression = match by {
        SeriesBy::Service => "toString(service_id)",
        SeriesBy::Server => "toString(server_id)",
        SeriesBy::Replica => "concat(toString(server_id), '/', replica)",
        SeriesBy::StatusClass => "concat(toString(intDiv(status, 100)), 'xx')",
        SeriesBy::Country => "country",
        SeriesBy::Path => "path",
    };
    let has = match table {
        TABLE_HOST_METRICS | TABLE_HOST_METRICS_1M => by == SeriesBy::Server,
        TABLE_CONTAINER_METRICS | TABLE_CONTAINER_METRICS_1M | TABLE_HTTP_1M => matches!(
            (table, by),
            (_, SeriesBy::Service | SeriesBy::Server)
                | (
                    TABLE_CONTAINER_METRICS | TABLE_CONTAINER_METRICS_1M,
                    SeriesBy::Replica
                )
        ),
        _ => true,
    };
    has.then_some(expression)
}

/// The name `by` has in parameters and labels.
pub fn by_name(by: SeriesBy) -> &'static str {
    match by {
        SeriesBy::Service => "service",
        SeriesBy::Server => "server",
        SeriesBy::Replica => "replica",
        SeriesBy::StatusClass => "status_class",
        SeriesBy::Country => "country",
        SeriesBy::Path => "path",
    }
}

/// How a metric is read from one table: `inner` aggregates one entity's
/// rows in a minute (requests: in a step) into `x` (and `y`), `outer`
/// combines the entities, and `rank` orders request groups for the top ten
/// (host and container groups are ranked by their total, the sum of `x`).
pub struct Agg {
    pub inner: String,
    pub outer: &'static str,
    pub rank: &'static str,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub enum Metric {
    Cpu,
    Memory,
    CpuPercent,
    MemoryPercent,
    NetworkRx,
    NetworkTx,
    DiskRead,
    DiskWrite,
    Load1,
    DiskUsed,
    Requests,
    Errors4xx,
    Errors5xx,
    ErrorRate,
    P50,
    P95,
    P99,
    Egress,
    /// The number of requests: the summary's tile, not a chart's metric.
    RequestsCount,
}

/// The metrics a chart may ask for by name.
const CHARTED: [Metric; 18] = [
    Metric::Cpu,
    Metric::Memory,
    Metric::CpuPercent,
    Metric::MemoryPercent,
    Metric::NetworkRx,
    Metric::NetworkTx,
    Metric::DiskRead,
    Metric::DiskWrite,
    Metric::Load1,
    Metric::DiskUsed,
    Metric::Requests,
    Metric::Errors4xx,
    Metric::Errors5xx,
    Metric::ErrorRate,
    Metric::P50,
    Metric::P95,
    Metric::P99,
    Metric::Egress,
];

impl Metric {
    /// A chart's metric by name.
    pub fn parse(name: &str) -> Option<Self> {
        CHARTED.into_iter().find(|m| m.name() == name)
    }

    pub fn name(self) -> &'static str {
        match self {
            Self::Cpu => "cpu",
            Self::Memory => "memory",
            Self::CpuPercent => "cpu_percent",
            Self::MemoryPercent => "memory_percent",
            Self::NetworkRx => "network_rx",
            Self::NetworkTx => "network_tx",
            Self::DiskRead => "disk_read",
            Self::DiskWrite => "disk_write",
            Self::Load1 => "load1",
            Self::DiskUsed => "disk_used",
            Self::Requests => "requests",
            Self::Errors4xx => "errors_4xx",
            Self::Errors5xx => "errors_5xx",
            Self::ErrorRate => "error_rate",
            Self::P50 => "p50",
            Self::P95 => "p95",
            Self::P99 => "p99",
            Self::Egress => "egress",
            Self::RequestsCount => "requests_count",
        }
    }

    pub fn label(self) -> &'static str {
        match self {
            Self::Cpu | Self::CpuPercent => "CPU",
            Self::Memory | Self::MemoryPercent => "Memory",
            Self::NetworkRx => "Network in",
            Self::NetworkTx => "Network out",
            Self::DiskRead => "Disk read",
            Self::DiskWrite => "Disk write",
            Self::Load1 => "Load",
            Self::DiskUsed => "Disk used",
            Self::Requests | Self::RequestsCount => "Requests",
            Self::Errors4xx => "4xx",
            Self::Errors5xx => "5xx",
            Self::ErrorRate => "Error rate",
            Self::P50 => "p50",
            Self::P95 => "p95",
            Self::P99 => "p99",
            Self::Egress => "Egress",
        }
    }

    pub fn unit(self) -> HistoryUnit {
        match self {
            Self::Cpu => HistoryUnit::Cores,
            Self::CpuPercent | Self::MemoryPercent | Self::ErrorRate => HistoryUnit::Percent,
            Self::Memory | Self::DiskUsed | Self::Egress => HistoryUnit::Bytes,
            Self::NetworkRx | Self::NetworkTx | Self::DiskRead | Self::DiskWrite => {
                HistoryUnit::BytesPerSecond
            }
            Self::Load1 => HistoryUnit::Load,
            Self::Requests | Self::Errors4xx | Self::Errors5xx => HistoryUnit::RequestsPerMinute,
            Self::P50 | Self::P95 | Self::P99 => HistoryUnit::Milliseconds,
            Self::RequestsCount => HistoryUnit::Count,
        }
    }

    /// A step with no rows is 0, not missing.
    pub fn counter(self) -> bool {
        matches!(
            self,
            Self::Requests | Self::Errors4xx | Self::Errors5xx | Self::Egress | Self::RequestsCount
        )
    }

    /// Per minute: the last, partial step is over the time it has run.
    pub fn rate(self) -> bool {
        matches!(self, Self::Requests | Self::Errors4xx | Self::Errors5xx)
    }

    /// Kept only per host.
    fn host_only(self) -> bool {
        matches!(
            self,
            Self::CpuPercent | Self::MemoryPercent | Self::Load1 | Self::DiskUsed
        )
    }

    /// The column a host or container average reads.
    fn column(self) -> Option<&'static str> {
        match self {
            Self::Cpu => Some("cpu_cores"),
            Self::Memory => Some("mem_used"),
            Self::NetworkRx => Some("net_rx"),
            Self::NetworkTx => Some("net_tx"),
            Self::DiskRead => Some("disk_read"),
            Self::DiskWrite => Some("disk_write"),
            Self::Load1 => Some("load1"),
            _ => None,
        }
    }

    /// Whether the metric is read from requests.
    fn is_http(self) -> bool {
        matches!(
            self,
            Self::Requests
                | Self::Errors4xx
                | Self::Errors5xx
                | Self::ErrorRate
                | Self::P50
                | Self::P95
                | Self::P99
                | Self::Egress
                | Self::RequestsCount
        )
    }

    /// Whether the host tables keep it.
    fn on_hosts(self) -> bool {
        matches!(
            self,
            Self::Cpu
                | Self::Memory
                | Self::CpuPercent
                | Self::MemoryPercent
                | Self::NetworkRx
                | Self::NetworkTx
                | Self::Load1
                | Self::DiskUsed
        )
    }

    /// How the metric is read from `table`.
    pub fn agg(self, table: &str) -> Option<Agg> {
        let rollup = matches!(
            table,
            TABLE_HOST_METRICS_1M | TABLE_CONTAINER_METRICS_1M | TABLE_HTTP_1M
        );
        match Family::of(table) {
            Family::Http => self.http_agg(rollup),
            Family::Host if !self.on_hosts() => None,
            Family::Container if self.host_only() || self.is_http() => None,
            Family::Host | Family::Container => Some(self.metric_agg(rollup)),
        }
    }

    fn metric_agg(self, rollup: bool) -> Agg {
        let (inner, outer) = match (self, rollup) {
            (Self::CpuPercent, false) => (
                "avg(cpu_cores) AS x, max(cores) AS y".to_owned(),
                "sum(x) * 100 / nullIf(sum(y), 0)",
            ),
            (Self::CpuPercent, true) => (
                "avgMerge(cpu_cores_avg) AS x, maxMerge(cores) AS y".to_owned(),
                "sum(x) * 100 / nullIf(sum(y), 0)",
            ),
            (Self::MemoryPercent, false) => (
                "avg(mem_used) AS x, max(mem_total) AS y".to_owned(),
                "sum(x) * 100 / nullIf(sum(y), 0)",
            ),
            (Self::MemoryPercent, true) => (
                "avgMerge(mem_used_avg) AS x, maxMerge(mem_total) AS y".to_owned(),
                "sum(x) * 100 / nullIf(sum(y), 0)",
            ),
            (Self::DiskUsed, false) => ("max(disk_used) AS x".to_owned(), "sum(x)"),
            (Self::DiskUsed, true) => ("maxMerge(disk_used_max) AS x".to_owned(), "sum(x)"),
            (_, false) => (
                format!("avg({}) AS x", self.column().unwrap_or("0")),
                "sum(x)",
            ),
            (_, true) => (
                format!("avgMerge({}_avg) AS x", self.column().unwrap_or("0")),
                "sum(x)",
            ),
        };
        Agg {
            inner,
            outer,
            rank: "",
        }
    }

    fn http_agg(self, rollup: bool) -> Option<Agg> {
        let (raw, rolled, rank_raw, rank_rolled) = match self {
            Self::Requests => (
                "count() * 60 / {step:Int64}",
                "sum(requests) * 60 / {step:Int64}",
                "count()",
                "sum(requests)",
            ),
            Self::Errors4xx => (
                "countIf(status >= 400 AND status < 500) * 60 / {step:Int64}",
                "sum(errors_4xx) * 60 / {step:Int64}",
                "countIf(status >= 400 AND status < 500)",
                "sum(errors_4xx)",
            ),
            Self::Errors5xx => (
                "countIf(status >= 500) * 60 / {step:Int64}",
                "sum(errors_5xx) * 60 / {step:Int64}",
                "countIf(status >= 500)",
                "sum(errors_5xx)",
            ),
            Self::ErrorRate => (
                "countIf(status >= 500) * 100 / count()",
                "if(sum(requests) = 0, NULL, sum(errors_5xx) * 100 / sum(requests))",
                "countIf(status >= 500)",
                "sum(errors_5xx)",
            ),
            Self::P50 => (
                "quantile(0.5)(duration_us) / 1000",
                "quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[1] / 1000",
                "count()",
                "sum(requests)",
            ),
            Self::P95 => (
                "quantile(0.95)(duration_us) / 1000",
                "quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[2] / 1000",
                "count()",
                "sum(requests)",
            ),
            Self::P99 => (
                "quantile(0.99)(duration_us) / 1000",
                "quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[3] / 1000",
                "count()",
                "sum(requests)",
            ),
            Self::Egress => (
                "sum(tx_bytes)",
                "sum(tx_bytes)",
                "sum(tx_bytes)",
                "sum(tx_bytes)",
            ),
            Self::RequestsCount => ("count()", "sum(requests)", "count()", "sum(requests)"),
            _ => return None,
        };
        let (inner, rank) = if rollup {
            (rolled, rank_rolled)
        } else {
            (raw, rank_raw)
        };
        Some(Agg {
            inner: format!("{inner} AS x"),
            outer: "any(x)",
            rank,
        })
    }

    /// The table the metric is read from for a scope and grouping, or the
    /// warning why it can't be.
    pub fn table(
        self,
        scope: Scope,
        by: Option<SeriesBy>,
        rollup: bool,
    ) -> Result<&'static str, String> {
        let by_host = matches!(by, None | Some(SeriesBy::Server));
        if self.is_http() {
            let rolls = matches!(by, None | Some(SeriesBy::Service | SeriesBy::Server));
            return Ok(if rollup && rolls {
                TABLE_HTTP_1M
            } else {
                TABLE_HTTP
            });
        }
        if self.on_hosts() && scope.per_host() && by_host {
            return Ok(if rollup {
                TABLE_HOST_METRICS_1M
            } else {
                TABLE_HOST_METRICS
            });
        }
        let name = self.name();
        if self.host_only() {
            return Err(if scope.per_host() {
                format!(
                    "W_METRIC_UNAVAILABLE: {name} can't be split by {}",
                    by.map_or("", by_name)
                )
            } else {
                format!(
                    "W_METRIC_UNAVAILABLE: {name} is kept per server, not per {}",
                    scope.name()
                )
            });
        }
        if let Some(by) = by
            && group(TABLE_CONTAINER_METRICS, by).is_none()
        {
            return Err(format!(
                "W_METRIC_UNAVAILABLE: {name} can't be split by {}",
                by_name(by)
            ));
        }
        Ok(if rollup {
            TABLE_CONTAINER_METRICS_1M
        } else {
            TABLE_CONTAINER_METRICS
        })
    }
}
