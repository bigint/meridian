//! The explorer: an MQL query's page of rows and its histogram.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};
use utoipa::{ToResponse, ToSchema};

// Blank cursors and a missing limit or histogram are left out, as Go read
// them.
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct QueryRequest {
    /// An MQL query, such as logs{level=error} checkout. Words with no source search logs.
    pub query: String,
    /// Unix seconds
    pub from: i64,
    /// Unix seconds; rows before it
    pub to: i64,
    /// A cursor from an earlier page: the rows older than it
    #[serde(default)]
    pub before: String,
    /// A cursor from an earlier page: the rows newer than it, the oldest first in the page
    #[serde(default)]
    pub after: String,
    /// Rows a page; 100 when left out
    #[schema(value_type = Option<isize>, nullable = false, minimum = 1, maximum = 1000)]
    pub limit: Option<i64>,
    /// Whether to count the histogram; true when left out. False skips that read, and the answer's histogram has its step and no buckets.
    #[schema(nullable = false)]
    pub histogram: Option<bool>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "snake_case")]
pub enum QuerySource {
    Logs,
    BuildLogs,
    Http,
}

// Each row is the source's own columns; keys are written sorted, as Go's
// maps were.
#[allow(
    clippy::doc_markdown,
    reason = "the doc comments are the contract's descriptions, word for word"
)]
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct QueryResult {
    #[schema(inline)]
    pub source: QuerySource,
    /// The rows' fields, in order
    pub columns: Vec<String>,
    /// Newest first. Every row has id (also its cursor), ts (RFC 3339 with nanoseconds), service (its name now, or "deleted service <id>"), service_id and deployment. logs rows add level, server, server_id, replica, stream, message and attributes; build_logs rows add level and message; http rows add status, method, host, path, query, duration_us, server, server_id, replica, client_ip, country, user_agent, proto, rx_bytes, tx_bytes and cf_ray.
    pub rows: Vec<BTreeMap<String, serde_json::Value>>,
    /// The cursor for older rows; absent when this page reaches the start of the range
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub before: Option<String>,
    /// The cursor for newer rows (the newest row's)
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub after: Option<String>,
    /// Unix seconds: the range's start, when this page reaches it
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub oldest: Option<i64>,
    /// Unix seconds; later than asked when the range was shortened
    pub from: i64,
    /// Unix seconds
    pub to: i64,
    pub histogram: QueryHistogram,
    /// Such as W_RANGE_SHORTENED: logs is kept for 14 days
    pub warnings: Vec<String>,
}

/// Every row the query keeps in the range, about 60 steps, by level (logs, build_logs) or status class (http).
#[allow(
    clippy::doc_markdown,
    reason = "the doc comment is the contract's description, word for word"
)]
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct QueryHistogram {
    /// Seconds
    pub step: i64,
    pub buckets: Vec<QueryBucket>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct QueryBucket {
    /// The step's start, Unix seconds
    pub t: i64,
    /// Rows by level or by status class (2xx)
    pub counts: BTreeMap<String, i64>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
pub enum QueryErrorCode {
    #[serde(rename = "E_PARSE")]
    Parse,
    #[serde(rename = "E_UNKNOWN_SOURCE")]
    UnknownSource,
    #[serde(rename = "E_UNKNOWN_FIELD")]
    UnknownField,
    #[serde(rename = "E_BAD_VALUE")]
    BadValue,
    #[serde(rename = "E_NOT_SUPPORTED_YET")]
    NotSupportedYet,
    #[serde(rename = "E_RANGE")]
    Range,
    #[serde(rename = "E_PAGE")]
    Page,
    #[serde(rename = "E_LIMIT")]
    Limit,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct QueryError {
    #[schema(inline)]
    pub code: QueryErrorCode,
    pub message: String,
    /// The byte offset in the query the error is about
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(value_type = Option<isize>, nullable = false)]
    pub pos: Option<usize>,
}

/// The query can't be run as written (E_PARSE, E_UNKNOWN_SOURCE, E_UNKNOWN_FIELD, E_BAD_VALUE, E_NOT_SUPPORTED_YET), the range is wrong (E_RANGE), the cursor or limit is wrong (E_PAGE), or the query hit a limit (E_LIMIT).
#[allow(
    clippy::doc_markdown,
    reason = "the doc comment is the contract's description, word for word"
)]
#[derive(ToResponse)]
pub struct QueryInvalid(pub QueryError);
