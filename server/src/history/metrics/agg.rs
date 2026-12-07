use crate::clickhouse::{
    TABLE_CONTAINER_METRICS_1M, TABLE_HOST_METRICS_1M, TABLE_HTTP_1M, TABLE_HTTP_SPLIT_1M,
};

use super::{Agg, Family, Metric};

impl Metric {
    pub fn agg(self, table: &str) -> Option<Agg> {
        match Family::of(table) {
            Family::Http => self.http_agg(table),
            Family::Host | Family::Container => Some(self.metric_agg(matches!(
                table,
                TABLE_HOST_METRICS_1M | TABLE_CONTAINER_METRICS_1M
            ))),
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

    /// Each pair is the value and how it ranks groups: on `http`, on `http_1m`, then on `http_split_1m`.
    fn http_agg(self, table: &str) -> Option<Agg> {
        let (raw, minute, split) = match self {
            Self::Requests => (
                ("count() * 60 / {step:Int64}", "count()"),
                ("sum(requests) * 60 / {step:Int64}", "sum(requests)"),
                ("sum(requests) * 60 / {step:Int64}", "sum(requests)"),
            ),
            Self::Errors4xx => (
                (
                    "countIf(status >= 400 AND status < 500) * 60 / {step:Int64}",
                    "countIf(status >= 400 AND status < 500)",
                ),
                ("sum(errors_4xx) * 60 / {step:Int64}", "sum(errors_4xx)"),
                (
                    "sumIf(requests, status >= 400 AND status < 500) * 60 / {step:Int64}",
                    "sumIf(requests, status >= 400 AND status < 500)",
                ),
            ),
            Self::Errors5xx => (
                (
                    "countIf(status >= 500) * 60 / {step:Int64}",
                    "countIf(status >= 500)",
                ),
                ("sum(errors_5xx) * 60 / {step:Int64}", "sum(errors_5xx)"),
                (
                    "sumIf(requests, status >= 500) * 60 / {step:Int64}",
                    "sumIf(requests, status >= 500)",
                ),
            ),
            Self::ErrorRate => (
                (
                    "countIf(status >= 500) * 100 / count()",
                    "countIf(status >= 500)",
                ),
                (
                    "if(sum(requests) = 0, NULL, sum(errors_5xx) * 100 / sum(requests))",
                    "sum(errors_5xx)",
                ),
                (
                    "if(sum(requests) = 0, NULL, sumIf(requests, status >= 500) * 100 / sum(requests))",
                    "sumIf(requests, status >= 500)",
                ),
            ),
            Self::P50 => (
                ("quantile(0.5)(duration_us) / 1000", "count()"),
                MERGED_P50,
                MERGED_P50,
            ),
            Self::P95 => (
                ("quantile(0.95)(duration_us) / 1000", "count()"),
                MERGED_P95,
                MERGED_P95,
            ),
            Self::P99 => (
                ("quantile(0.99)(duration_us) / 1000", "count()"),
                MERGED_P99,
                MERGED_P99,
            ),
            Self::Egress => (
                ("sum(tx_bytes)", "sum(tx_bytes)"),
                ("sum(tx_bytes)", "sum(tx_bytes)"),
                ("sum(tx_bytes)", "sum(tx_bytes)"),
            ),
            Self::RequestsCount => (
                ("count()", "count()"),
                ("sum(requests)", "sum(requests)"),
                ("sum(requests)", "sum(requests)"),
            ),
            _ => return None,
        };
        let (inner, rank) = match table {
            TABLE_HTTP_1M => minute,
            TABLE_HTTP_SPLIT_1M => split,
            _ => raw,
        };
        Some(Agg {
            inner: format!("{inner} AS x"),
            outer: "any(x)",
            rank,
        })
    }
}

const MERGED_P50: (&str, &str) = (
    "quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[1] / 1000",
    "sum(requests)",
);
const MERGED_P95: (&str, &str) = (
    "quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[2] / 1000",
    "sum(requests)",
);
const MERGED_P99: (&str, &str) = (
    "quantilesMerge(0.5, 0.95, 0.99)(duration_us_q)[3] / 1000",
    "sum(requests)",
);
