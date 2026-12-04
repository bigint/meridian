//! Observability settings: the `ClickHouse` connection, its tables, retention,
//! and each server's collection.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::ToSchema;

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ObservabilityTable {
    pub table: String,
    pub rows: i64,
    pub bytes: i64,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub oldest: Option<OffsetDateTime>,
}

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

// `version` and `tables` are only filled while ClickHouse is connected and
// ready; `version` is blank otherwise.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Observability {
    pub connected: bool,
    #[schema(required)]
    pub url: Option<String>,
    #[schema(required)]
    pub user: Option<String>,
    #[schema(required)]
    pub database: Option<String>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub connected_at: Option<OffsetDateTime>,
    pub ready: bool,
    pub version: String,
    #[schema(value_type = isize)]
    pub event_days: i64,
    #[schema(value_type = isize)]
    pub metrics_days: i64,
    pub tables: Vec<ObservabilityTable>,
    pub servers: Vec<CollectServer>,
}

// The handler checks the bounds, so they are as wide as a form can send.
#[derive(Debug, Clone, Copy, Deserialize, ToSchema)]
pub struct ObservabilityRetention {
    #[schema(value_type = isize)]
    pub event_days: i64,
    #[schema(value_type = isize)]
    pub metrics_days: i64,
}

// No `Debug`: it carries a password. A missing key reads as blank; a blank
// password keeps the saved one.
#[derive(Clone, Deserialize, ToSchema)]
pub struct ClickHouseConnectionInput {
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub user: String,
    #[serde(default)]
    pub password: String,
    #[serde(default)]
    pub database: String,
}

// `confirm` must be "meridian"; a missing key reads as blank.
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct DeleteDataInput {
    #[serde(default)]
    pub confirm: String,
}
