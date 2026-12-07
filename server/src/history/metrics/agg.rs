use crate::clickhouse::{TABLE_CONTAINER_METRICS_1M, TABLE_HOST_METRICS_1M, TABLE_HTTP_1M};

use super::{Agg, Family, Metric};

impl Metric {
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
}
