//! History's state for the pages that show it: whether `ClickHouse` is set and
//! answering, how long it keeps data, and each server's collection.

use std::collections::BTreeMap;

use serde::Serialize;
use time::OffsetDateTime;
use utoipa::ToSchema;

// How one of a server's sources (metrics, logs, requests) is shipping. A
// blank error is null.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct CollectSource {
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub last_batch_at: Option<OffsetDateTime>,
    pub rows_dropped_1h: i64,
    #[schema(required)]
    pub last_error: Option<String>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct CollectServer {
    pub server_id: i64,
    pub name: String,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub reported_at: Option<OffsetDateTime>,
    pub sources: BTreeMap<String, CollectSource>,
}

// `ready` is whether ClickHouse answers.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Observability {
    pub ready: bool,
    #[schema(value_type = isize)]
    pub event_days: i64,
    #[schema(value_type = isize)]
    pub metrics_days: i64,
    pub servers: Vec<CollectServer>,
}
