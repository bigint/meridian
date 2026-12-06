//! History: stored metrics as lines, headline tiles and top lists, read from
//! `ClickHouse`.

use serde::{Deserialize, Serialize};
use utoipa::openapi::RefOr;
use utoipa::openapi::response::Response;
use utoipa::openapi::schema::{
    ArrayBuilder, KnownFormat, ObjectBuilder, Schema, SchemaFormat, SchemaType, Type,
};
use utoipa::{IntoParams, PartialSchema, ToResponse, ToSchema};
use uuid::Uuid;

use super::schema::{enum_with_default, json_response};

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
pub enum HistoryErrorCode {
    #[serde(rename = "E_HISTORY_UNAVAILABLE")]
    Unavailable,
    #[serde(rename = "E_PARAM")]
    Param,
}

// Every history answer's error body; `message` says, for people, what is
// wrong: that ClickHouse isn't answering, or what is wrong with a parameter.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct HistoryError {
    #[schema(inline)]
    pub code: HistoryErrorCode,
    pub message: String,
}

// The 503 answer of every route that reads ClickHouse.
pub struct HistoryUnavailable;

impl<'r> ToResponse<'r> for HistoryUnavailable {
    fn response() -> (&'r str, RefOr<Response>) {
        json_response::<HistoryError>(
            "HistoryUnavailable",
            "ClickHouse isn't answering (E_HISTORY_UNAVAILABLE).",
        )
    }
}

// The 422 answer of every history read.
pub struct HistoryInvalid;

impl<'r> ToResponse<'r> for HistoryInvalid {
    fn response() -> (&'r str, RefOr<Response>) {
        json_response::<HistoryError>("HistoryInvalid", "A parameter is wrong (E_PARAM).")
    }
}

// `[t, v]`: `t` in Unix seconds, `v` null where nothing was kept. A tuple
// struct is a JSON array, and `t` stays an integer on the wire.
#[derive(Debug, Clone, Copy, PartialEq, Serialize)]
pub struct HistoryPoint(pub i64, pub Option<f64>);

// Written by hand: the derive has no fixed-length array of a nullable item.
impl PartialSchema for HistoryPoint {
    fn schema() -> RefOr<Schema> {
        let value = ObjectBuilder::new()
            .schema_type(SchemaType::from_iter([Type::Number, Type::Null]))
            .format(Some(SchemaFormat::KnownFormat(KnownFormat::Double)));
        ArrayBuilder::new()
            .description(Some(
                "[t, v]: t is Unix seconds and never null; v is the value, null where nothing was kept.",
            ))
            .min_items(Some(2))
            .max_items(Some(2))
            .items(value)
            .into()
    }
}

impl ToSchema for HistoryPoint {}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum HistoryUnit {
    Cores,
    Percent,
    Bytes,
    #[serde(rename = "bytes/s")]
    BytesPerSecond,
    Load,
    #[serde(rename = "req/min")]
    RequestsPerMinute,
    #[serde(rename = "ms")]
    Milliseconds,
    Count,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct HistoryLine {
    /// The metric, or metric:group with by
    pub key: String,
    pub metric: String,
    /// The group's key with by; "other" for the rest past the top 10
    #[schema(required)]
    pub group: Option<String>,
    pub label: String,
    pub unit: HistoryUnit,
    pub points: Vec<HistoryPoint>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct DeployMarker {
    /// Unix seconds
    pub at: i64,
    pub deployment_id: Uuid,
    pub service_id: Uuid,
    pub label: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
pub enum HistoryWarningCode {
    #[serde(rename = "W_RANGE_SHORTENED")]
    RangeShortened,
    #[serde(rename = "W_METRIC_UNAVAILABLE")]
    MetricUnavailable,
}

/// What an answer left out, said for people in message: W_RANGE_SHORTENED when table keeps only days of data, so the range starts later; W_METRIC_UNAVAILABLE when metric can't be read as asked.
#[allow(
    clippy::doc_markdown,
    reason = "the doc comment is the contract's description, word for word"
)]
#[derive(Debug, Clone, PartialEq, Eq, Serialize, ToSchema)]
pub struct HistoryWarning {
    #[schema(inline)]
    pub code: HistoryWarningCode,
    /// Such as "http is kept for 14 days"
    pub message: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub table: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(value_type = Option<isize>, nullable = false)]
    pub days: Option<i64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub metric: Option<String>,
}

impl HistoryWarning {
    /// `table` keeps only `days` days, so the range starts later.
    pub fn range_shortened(table: &str, days: i64) -> Self {
        Self {
            code: HistoryWarningCode::RangeShortened,
            message: format!("{table} is kept for {days} days"),
            table: Some(table.to_owned()),
            days: Some(days),
            metric: None,
        }
    }

    /// `metric` can't be read as asked; `message` says why.
    pub fn metric_unavailable(metric: &str, message: String) -> Self {
        Self {
            code: HistoryWarningCode::MetricUnavailable,
            message,
            table: None,
            days: None,
            metric: Some(metric.to_owned()),
        }
    }
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct HistorySeries {
    /// Unix seconds
    pub from: i64,
    /// Unix seconds
    pub to: i64,
    /// Seconds
    #[schema(value_type = isize)]
    pub step: i64,
    pub series: Vec<HistoryLine>,
    pub deploys: Vec<DeployMarker>,
    pub warnings: Vec<HistoryWarning>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "snake_case")]
pub enum TileKey {
    Requests,
    ErrorRate,
    P95,
    Cpu,
    Memory,
    Egress,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct HistoryTile {
    #[schema(inline)]
    pub key: TileKey,
    #[schema(required)]
    pub value: Option<f64>,
    /// Null where the range before is older than retention keeps
    #[schema(required)]
    pub previous: Option<f64>,
    pub unit: HistoryUnit,
    pub spark: Vec<HistoryPoint>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct HistorySummary {
    pub from: i64,
    pub to: i64,
    pub tiles: Vec<HistoryTile>,
    pub warnings: Vec<HistoryWarning>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct HistoryTopRow {
    pub key: String,
    /// How the key reads: a service's name, else the key as it is
    pub label: String,
    pub requests: i64,
    /// Responses with status 500 and up
    pub errors: i64,
    /// Milliseconds
    #[schema(required)]
    pub p95: Option<f64>,
    /// Bytes sent to clients
    pub bytes: i64,
}

// The rows, busiest first.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct HistoryTop {
    pub rows: Vec<HistoryTopRow>,
    pub warnings: Vec<HistoryWarning>,
}

// What a history read is about. Every scope but the fleet names one row by
// `id`.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum HistoryScope {
    Fleet,
    Server,
    Project,
    Service,
    Deployment,
}

// How far back a history read goes; an hour when left out.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize, ToSchema)]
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

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, ToSchema)]
#[serde(rename_all = "snake_case")]
pub enum SeriesBy {
    Service,
    Server,
    Replica,
    StatusClass,
    Country,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, ToSchema)]
#[serde(rename_all = "snake_case")]
pub enum TopBy {
    Service,
    Country,
    Status,
    ClientIp,
}

// `GET /api/history/series`.
#[allow(
    clippy::doc_markdown,
    reason = "the doc comments are the contract's descriptions, word for word"
)]
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct HistorySeriesParams {
    #[param(inline)]
    pub scope: HistoryScope,
    /// The server, project, service or deployment; not for fleet.
    pub id: Option<Uuid>,
    /// Comma list: cpu, cpu_percent, memory, memory_percent, network_rx, network_tx, disk_read, disk_write, load1, disk_used, requests, errors_4xx, errors_5xx, error_rate, p50, p95, p99, egress
    pub metrics: String,
    #[serde(default)]
    #[param(schema_with = enum_with_default::<HistoryRange>)]
    pub range: HistoryRange,
    #[param(inline)]
    pub by: Option<SeriesBy>,
}

// `GET /api/history/summary`.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct HistorySummaryParams {
    #[param(inline)]
    pub scope: HistoryScope,
    /// The server, project, service or deployment; not for fleet.
    pub id: Option<Uuid>,
    #[serde(default)]
    #[param(schema_with = enum_with_default::<HistoryRange>)]
    pub range: HistoryRange,
}

// `GET /api/history/top`.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct HistoryTopParams {
    #[param(inline)]
    pub scope: HistoryScope,
    /// The server, project, service or deployment; not for fleet.
    pub id: Option<Uuid>,
    #[serde(default)]
    #[param(schema_with = enum_with_default::<HistoryRange>)]
    pub range: HistoryRange,
    #[param(inline)]
    pub by: TopBy,
    #[param(value_type = Option<isize>, minimum = 1, maximum = 50)]
    pub limit: Option<i64>,
}
