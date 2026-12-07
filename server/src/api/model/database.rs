use serde::{Deserialize, Serialize};
use ts_rs::TS;

#[derive(Debug, Clone, Serialize, TS)]
pub struct Database {
    pub postgres: PostgresHealth,
    pub clickhouse: ClickHouseHealth,
}

// `version` and `bytes` are read only while it answers.
#[derive(Debug, Clone, Serialize, TS)]
pub struct PostgresHealth {
    pub ready: bool,
    pub version: String,
    pub bytes: Option<i64>,
}

// `version` and `tables` are read only while ClickHouse answers.
#[derive(Debug, Clone, Serialize, TS)]
pub struct ClickHouseHealth {
    pub ready: bool,
    pub version: String,
    pub event_days: i64,
    pub metrics_days: i64,
    pub tables: Vec<ClickHouseTable>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct ClickHouseTable {
    pub table: String,
    pub rows: i64,
    pub bytes: i64,
}

// The handler checks the bounds, so they are as wide as a form can send.
#[derive(Debug, Clone, Copy, Deserialize, TS)]
pub struct RetentionInput {
    pub event_days: i64,
    pub metrics_days: i64,
}

// `confirm` must be "meridian"; a missing key reads as blank.
#[derive(Debug, Clone, Deserialize, TS)]
pub struct DeleteHistoryInput {
    #[serde(default)]
    pub confirm: String,
}
