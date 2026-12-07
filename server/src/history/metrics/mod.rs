mod agg;

use crate::api::model::{HistoryUnit, HistoryWarning, SeriesBy};
use crate::clickhouse::{
    TABLE_CONTAINER_METRICS, TABLE_CONTAINER_METRICS_1M, TABLE_HOST_METRICS, TABLE_HOST_METRICS_1M,
    TABLE_HTTP, TABLE_HTTP_1M,
};

use super::ranges::Scope;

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

    /// Averaged per entity per minute, summed over entities, then averaged over the step.
    pub fn entity(self) -> &'static str {
        match self {
            Self::Host => "server_id",
            Self::Container => "concat(toString(server_id), '/', replica)",
            Self::Http => "0",
        }
    }
}

pub fn group(table: &str, by: SeriesBy) -> Option<&'static str> {
    let expression = match by {
        SeriesBy::Service => "toString(service_id)",
        SeriesBy::Server => "toString(server_id)",
        SeriesBy::Replica => "concat(toString(server_id), '/', replica)",
        SeriesBy::StatusClass => "concat(toString(intDiv(status, 100)), 'xx')",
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

pub fn by_name(by: SeriesBy) -> &'static str {
    match by {
        SeriesBy::Service => "service",
        SeriesBy::Server => "server",
        SeriesBy::Replica => "replica",
        SeriesBy::StatusClass => "status_class",
    }
}

/// `inner` aggregates one entity's rows, `outer` combines entities, `rank` orders request groups.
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
    /// The summary's tile, not a chart's metric.
    RequestsCount,
}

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

    fn host_only(self) -> bool {
        matches!(
            self,
            Self::CpuPercent | Self::MemoryPercent | Self::Load1 | Self::DiskUsed
        )
    }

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

    pub fn table(
        self,
        scope: Scope,
        by: Option<SeriesBy>,
        rollup: bool,
    ) -> Result<&'static str, HistoryWarning> {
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
            return Err(HistoryWarning::metric_unavailable(
                name,
                if scope.per_host() {
                    format!("{name} can't be split by {}", by.map_or("", by_name))
                } else {
                    format!("{name} is kept per server, not per {}", scope.name())
                },
            ));
        }
        if let Some(by) = by
            && group(TABLE_CONTAINER_METRICS, by).is_none()
        {
            return Err(HistoryWarning::metric_unavailable(
                name,
                format!("{name} can't be split by {}", by_name(by)),
            ));
        }
        Ok(if rollup {
            TABLE_CONTAINER_METRICS_1M
        } else {
            TABLE_CONTAINER_METRICS
        })
    }
}
