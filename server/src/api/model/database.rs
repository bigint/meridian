//! Settings → Database: the Postgres Meridian keeps its records in and the
//! `ClickHouse` it keeps history in, both run beside it by the installer.

use serde::{Deserialize, Serialize};
use utoipa::ToSchema;

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Database {
    pub postgres: PostgresHealth,
    pub clickhouse: ClickHouseHealth,
}

// `version` and `bytes` are read only while it answers: blank, and null,
// otherwise.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct PostgresHealth {
    pub ready: bool,
    pub version: String,
    #[schema(required)]
    pub bytes: Option<i64>,
}

// `version` and `tables` are read only while ClickHouse answers.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ClickHouseHealth {
    pub ready: bool,
    pub version: String,
    pub event_days: i64,
    pub metrics_days: i64,
    pub tables: Vec<ClickHouseTable>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ClickHouseTable {
    pub table: String,
    pub rows: i64,
    pub bytes: i64,
}

// The handler checks the bounds, so they are as wide as a form can send.
#[derive(Debug, Clone, Copy, Deserialize, ToSchema)]
pub struct RetentionInput {
    pub event_days: i64,
    pub metrics_days: i64,
}

// `confirm` must be "meridian"; a missing key reads as blank.
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct DeleteHistoryInput {
    #[serde(default)]
    #[schema(required)]
    pub confirm: String,
}
