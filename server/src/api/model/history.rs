use serde::{Deserialize, Serialize};
use ts_rs::TS;
use uuid::Uuid;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
pub enum HistoryErrorCode {
    #[serde(rename = "E_HISTORY_UNAVAILABLE")]
    Unavailable,
    #[serde(rename = "E_PARAM")]
    Param,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct HistoryError {
    pub code: HistoryErrorCode,
    pub message: String,
}

// A tuple struct is a JSON array, and `t` stays an integer on the wire.
#[derive(Debug, Clone, Copy, PartialEq, Serialize, TS)]
pub struct HistoryPoint(pub i64, pub Option<f64>);

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "lowercase")]
pub enum HistoryUnit {
    Cores,
    Percent,
    Bytes,
    #[serde(rename = "ms")]
    Milliseconds,
    Count,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct HistoryLine {
    /// The metric, or metric:group with by
    pub key: String,
    pub metric: String,
    /// The group's key with by; "other" for the rest past the top 10
    pub group: Option<String>,
    pub label: String,
    pub points: Vec<HistoryPoint>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct DeployMarker {
    /// Unix seconds
    pub at: i64,
    pub deployment_id: Uuid,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
pub enum HistoryWarningCode {
    #[serde(rename = "W_RANGE_SHORTENED")]
    RangeShortened,
    #[serde(rename = "W_METRIC_UNAVAILABLE")]
    MetricUnavailable,
}

/// What an answer left out: W_RANGE_SHORTENED or W_METRIC_UNAVAILABLE; message says it for people.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
pub struct HistoryWarning {
    pub code: HistoryWarningCode,
    /// Such as "http is kept for 14 days"
    pub message: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub table: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub days: Option<i64>,
}

impl HistoryWarning {
    pub fn range_shortened(table: &str, days: i64) -> Self {
        Self {
            code: HistoryWarningCode::RangeShortened,
            message: format!("{table} is kept for {days} days"),
            table: Some(table.to_owned()),
            days: Some(days),
        }
    }

    pub fn metric_unavailable(message: String) -> Self {
        Self {
            code: HistoryWarningCode::MetricUnavailable,
            message,
            table: None,
            days: None,
        }
    }
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct HistorySeries {
    /// Unix seconds
    pub from: i64,
    /// Unix seconds
    pub to: i64,
    /// Seconds
    pub step: i64,
    pub series: Vec<HistoryLine>,
    pub deploys: Vec<DeployMarker>,
    pub warnings: Vec<HistoryWarning>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "snake_case")]
pub enum TileKey {
    Requests,
    ErrorRate,
    P95,
    Cpu,
    Memory,
    Egress,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct HistoryTile {
    pub key: TileKey,
    pub value: Option<f64>,
    /// Null where the range before is older than retention keeps
    pub previous: Option<f64>,
    pub unit: HistoryUnit,
    /// Empty but for a deployment
    pub spark: Vec<HistoryPoint>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct HistorySummary {
    pub from: i64,
    pub to: i64,
    pub tiles: Vec<HistoryTile>,
    pub warnings: Vec<HistoryWarning>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct HistoryTopRow {
    pub key: String,
    /// The service's name; only by service
    #[serde(skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub label: Option<String>,
    pub requests: i64,
    /// Milliseconds; only by status
    #[serde(skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub p95: Option<f64>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct HistoryTop {
    pub rows: Vec<HistoryTopRow>,
    pub warnings: Vec<HistoryWarning>,
}

// Every scope but the fleet names one row by `id`.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, TS)]
#[serde(rename_all = "lowercase")]
pub enum HistoryScope {
    Fleet,
    Server,
    Project,
    Service,
    Deployment,
}

// An hour when left out.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize, TS)]
pub enum HistoryRange {
    #[default]
    #[serde(rename = "1h")]
    Hour,
    #[serde(rename = "6h")]
    SixHours,
    #[serde(rename = "24h")]
    Day,
    #[serde(rename = "7d")]
    Week,
    #[serde(rename = "30d")]
    Month,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, TS)]
#[serde(rename_all = "snake_case")]
pub enum SeriesBy {
    Service,
    Server,
    Replica,
    StatusClass,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, TS)]
#[serde(rename_all = "snake_case")]
pub enum TopBy {
    Service,
    Country,
    Status,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct HistorySeriesParams {
    pub scope: HistoryScope,
    /// The server, project, service or deployment; not for fleet.
    #[ts(optional = nullable)]
    pub id: Option<Uuid>,
    /// Comma list: cpu, cpu_percent, memory, memory_percent, network_rx, network_tx, disk_read, disk_write, load1, disk_used, requests, errors_4xx, errors_5xx, error_rate, p50, p95, p99, egress
    pub metrics: String,
    #[serde(default)]
    #[ts(optional = nullable)]
    pub range: HistoryRange,
    #[ts(optional = nullable)]
    pub by: Option<SeriesBy>,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct HistorySummaryParams {
    pub scope: HistoryScope,
    /// The server, project, service or deployment; not for fleet.
    #[ts(optional = nullable)]
    pub id: Option<Uuid>,
    #[serde(default)]
    #[ts(optional = nullable)]
    pub range: HistoryRange,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct HistoryTopParams {
    #[serde(default)]
    #[ts(optional = nullable)]
    pub range: HistoryRange,
    pub by: TopBy,
    #[ts(optional = nullable)]
    pub limit: Option<i64>,
}
