use std::collections::BTreeMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use ts_rs::TS;

use super::history::HistoryWarning;
// Blank cursors, missing filters and a missing limit or histogram are left out.
#[derive(Debug, Clone, Deserialize, TS)]
pub struct QueryRequest {
    pub source: QuerySource,
    #[serde(default)]
    #[ts(optional)]
    pub service: Option<Uuid>,
    /// logs and http only
    #[serde(default)]
    #[ts(optional)]
    pub server: Option<Uuid>,
    #[serde(default)]
    #[ts(optional)]
    pub deployment: Option<Uuid>,
    /// logs and http only: the start of a container id
    #[serde(default)]
    #[ts(optional = nullable)]
    pub replica: String,
    /// logs: any of these levels; every level when empty or left out
    #[serde(default)]
    #[ts(optional = nullable)]
    pub levels: Vec<QueryLevel>,
    // logs only
    #[serde(default)]
    #[ts(optional)]
    pub stream: Option<QueryStream>,
    /// http only: any of these classes; every status when empty or left out
    #[serde(default)]
    #[ts(optional = nullable)]
    pub status: Vec<QueryStatus>,
    /// Text the message (logs) or path (http) holds, any case
    #[serde(default)]
    #[ts(optional = nullable)]
    pub search: String,
    /// Unix seconds
    pub from: i64,
    /// Unix seconds; rows before it
    pub to: i64,
    /// A cursor from an earlier page: the rows older than it
    #[serde(default)]
    #[ts(optional = nullable)]
    pub before: String,
    /// Rows a page; 100 when left out
    #[ts(optional)]
    pub limit: Option<i64>,
    /// Count the histogram; true when left out. False returns only its step.
    #[ts(optional)]
    pub histogram: Option<bool>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, Serialize, TS)]
#[serde(rename_all = "snake_case")]
pub enum QuerySource {
    Logs,
    Http,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, TS)]
#[serde(rename_all = "lowercase")]
pub enum QueryLevel {
    Debug,
    Info,
    Warn,
    Error,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, TS)]
#[serde(rename_all = "lowercase")]
pub enum QueryStream {
    Stdout,
    Stderr,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, TS)]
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
#[derive(Debug, Clone, Serialize, TS)]
pub struct QueryResult {
    pub source: QuerySource,
    /// Newest first: id (its cursor), ts, service, service_id and deployment, plus the source's own columns.
    pub rows: Vec<BTreeMap<String, serde_json::Value>>,
    /// The cursor for older rows; absent when this page reaches the start of the range
    #[serde(skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub before: Option<String>,
    /// Unix seconds: the range's start, when this page reaches it
    #[serde(skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub oldest: Option<i64>,
    /// Unix seconds; later than asked when the range was shortened
    pub from: i64,
    /// Unix seconds
    pub to: i64,
    pub histogram: QueryHistogram,
    pub warnings: Vec<HistoryWarning>,
}

/// Rows by level or status class over about 60 steps.
#[derive(Debug, Clone, Serialize, TS)]
pub struct QueryHistogram {
    /// Seconds
    pub step: i64,
    pub buckets: Vec<QueryBucket>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct QueryBucket {
    /// The step's start, Unix seconds
    pub t: i64,
    /// Rows by level or by status class (2xx)
    pub counts: BTreeMap<String, i64>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
pub enum QueryErrorCode {
    #[serde(rename = "E_RANGE")]
    Range,
    #[serde(rename = "E_PAGE")]
    Page,
    #[serde(rename = "E_LIMIT")]
    Limit,
}

#[derive(Debug, Clone, Serialize, TS, thiserror::Error)]
#[error("{message}")]
pub struct QueryError {
    pub code: QueryErrorCode,
    pub message: String,
}

impl QueryError {
    pub fn new(code: QueryErrorCode, message: impl Into<String>) -> Self {
        Self {
            code,
            message: message.into(),
        }
    }
}
