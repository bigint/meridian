//! The explorer: a source and filters, answered as a page of rows and a
//! histogram.

use std::collections::BTreeMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use utoipa::openapi::RefOr;
use utoipa::openapi::response::Response;
use utoipa::{ToResponse, ToSchema};

use super::history::HistoryWarning;
use super::schema::json_response;

// Blank cursors, missing filters and a missing limit or histogram are left out.
#[allow(
    clippy::doc_markdown,
    reason = "the doc comments are the contract's descriptions, word for word"
)]
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct QueryRequest {
    #[schema(inline)]
    pub source: QuerySource,
    #[serde(default)]
    #[schema(value_type = Option<uuid::Uuid>, nullable = false)]
    pub service: Option<Uuid>,
    /// logs and http only
    #[serde(default)]
    #[schema(value_type = Option<uuid::Uuid>, nullable = false)]
    pub server: Option<Uuid>,
    #[serde(default)]
    #[schema(value_type = Option<uuid::Uuid>, nullable = false)]
    pub deployment: Option<Uuid>,
    /// logs and http only: the start of a container id
    #[serde(default)]
    pub replica: String,
    /// logs and build_logs: any of these levels; every level when empty or left out
    #[serde(default)]
    pub levels: Vec<QueryLevel>,
    // logs only
    #[serde(default)]
    #[schema(nullable = false)]
    pub stream: Option<QueryStream>,
    /// http only: any of these classes; every status when empty or left out
    #[serde(default)]
    pub status: Vec<QueryStatus>,
    /// Text the message (logs, build_logs) or path (http) holds, any case
    #[serde(default)]
    pub search: String,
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

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, Serialize, ToSchema)]
#[serde(rename_all = "snake_case")]
pub enum QuerySource {
    Logs,
    BuildLogs,
    Http,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum QueryLevel {
    Debug,
    Info,
    Warn,
    Error,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum QueryStream {
    Stdout,
    Stderr,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, ToSchema)]
pub enum QueryStatus {
    #[serde(rename = "2xx")]
    S2xx,
    #[serde(rename = "3xx")]
    S3xx,
    #[serde(rename = "4xx")]
    S4xx,
    #[serde(rename = "5xx")]
    S5xx,
}

// Each row is the source's own columns; keys are written sorted.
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
    /// Newest first. Every row has id (also its cursor), ts (RFC 3339 with nanoseconds), service (its name now, or "deleted service <id>"), service_id and deployment. logs rows add level, server, server_id, replica, stream, message and attributes; build_logs rows add level and message; http rows add status, method, host, path, query, duration_us, server, server_id, replica, client_ip, country, user_agent, proto, rx_bytes, tx_bytes, cf_ray and trace (X-Meridian-Trace: the Cloudflare location, each node's region, then the ray, `cf-lhr::edge-blr-01::<ray>`).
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
    pub warnings: Vec<HistoryWarning>,
}

/// Every row the filters keep in the range, about 60 steps, by level (logs, build_logs) or status class (http).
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
}

// The 422 answer of every explorer read.
pub struct QueryInvalid;

impl<'r> ToResponse<'r> for QueryInvalid {
    fn response() -> (&'r str, RefOr<Response>) {
        json_response::<QueryError>(
            "QueryInvalid",
            "The range is wrong (E_RANGE), the cursor or limit is wrong (E_PAGE), or the read hit a limit (E_LIMIT).",
        )
    }
}
