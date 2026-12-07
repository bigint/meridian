//! On 503, 401, 404 or 403 (not `E_WRONG_SERVER`) retry the batch; on other refusals drop it.

use std::fmt;
use std::str::FromStr;
use uuid::Uuid;

use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};
use time::OffsetDateTime;

pub const TELEMETRY_PATH: &str = "/agent/telemetry";

pub const BATCH_HEADER: &str = "X-Meridian-Batch";
/// Rows a token sends from another machine than its server's are refused.
pub const MACHINE_HEADER: &str = "X-Meridian-Machine";
pub const SKIPPED_HEADER: &str = "X-Meridian-Skipped";
pub const NDJSON_CONTENT_TYPE: &str = "application/x-ndjson";

pub const MAX_BATCH_ID_BYTES: usize = 64;
pub const MAX_TELEMETRY_BYTES: usize = 8 << 20;

/// Variants are in name order, so maps keyed by them list in that order.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, PartialOrd, Ord, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum Table {
    ContainerMetrics,
    HostMetrics,
    Http,
    Logs,
}

impl Table {
    pub const ALL: [Self; 4] = [
        Self::ContainerMetrics,
        Self::HostMetrics,
        Self::Http,
        Self::Logs,
    ];

    pub fn as_str(self) -> &'static str {
        match self {
            Self::ContainerMetrics => "container_metrics",
            Self::HostMetrics => "host_metrics",
            Self::Http => "http",
            Self::Logs => "logs",
        }
    }
}

impl fmt::Display for Table {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.as_str())
    }
}

#[derive(Debug, thiserror::Error)]
#[error("unknown telemetry table {0:?}")]
pub struct UnknownTable(String);

impl FromStr for Table {
    type Err = UnknownTable;

    fn from_str(s: &str) -> Result<Self, Self::Err> {
        Self::ALL
            .into_iter()
            .find(|table| table.as_str() == s)
            .ok_or_else(|| UnknownTable(s.to_owned()))
    }
}

pub trait Row: Serialize + DeserializeOwned {
    const TABLE: Table;
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Ids {
    pub project: Uuid,
    pub service: Uuid,
    pub deployment: Uuid,
}

/// Every 10 seconds; rates are bytes a second over that window.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct HostRow {
    #[serde(with = "time::serde::rfc3339")]
    pub ts: OffsetDateTime,
    pub cpu_cores: f64,
    pub cores: u32,
    pub mem_used: u64,
    pub mem_total: u64,
    pub load1: f64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub disk_used: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub disk_total: Option<u64>,
    pub net_rx: u64,
    pub net_tx: u64,
}

impl Row for HostRow {
    const TABLE: Table = Table::HostMetrics;
}

/// Every 10 seconds; rates are bytes a second over that window.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct ContainerRow {
    #[serde(with = "time::serde::rfc3339")]
    pub ts: OffsetDateTime,
    pub container: String,
    #[serde(flatten)]
    pub ids: Ids,
    pub cpu_cores: f64,
    /// 0 when unlimited.
    pub cpu_limit: f64,
    pub mem_used: u64,
    pub mem_limit: u64,
    pub net_rx: u64,
    pub net_tx: u64,
    pub disk_read: u64,
    pub disk_write: u64,
}

impl Row for ContainerRow {
    const TABLE: Table = Table::ContainerMetrics;
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct LogRow {
    #[serde(with = "time::serde::rfc3339")]
    pub ts: OffsetDateTime,
    pub container: String,
    #[serde(flatten)]
    pub ids: Ids,
    pub stream: LogStream,
    pub message: String,
}

impl Row for LogRow {
    const TABLE: Table = Table::Logs;
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum LogStream {
    Stdout,
    Stderr,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct HttpRow {
    #[serde(with = "time::serde::rfc3339")]
    pub ts: OffsetDateTime,
    pub container: String,
    #[serde(flatten)]
    pub ids: Ids,
    pub method: String,
    pub host: String,
    pub path: String,
    pub query: String,
    pub status: u16,
    pub duration_us: u64,
    pub rx_bytes: u64,
    pub tx_bytes: u64,
    pub client_ip: String,
    pub country: String,
    pub user_agent: String,
    pub proto: String,
    pub cf_ray: String,
    pub trace: String,
}

impl Row for HttpRow {
    const TABLE: Table = Table::Http;
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct SourceHealth {
    #[serde(with = "time::serde::rfc3339::option")]
    pub last_batch_at: Option<OffsetDateTime>,
    pub rows_dropped_1h: u64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last_error: Option<String>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub struct TelemetryRefusal {
    pub code: TelemetryCode,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
pub enum TelemetryCode {
    #[serde(rename = "E_SERVER_UNKNOWN")]
    ServerUnknown,
    #[serde(rename = "E_WRONG_SERVER")]
    WrongServer,
    #[serde(rename = "E_HISTORY_UNAVAILABLE")]
    HistoryUnavailable,
    #[serde(rename = "E_BAD_TABLE")]
    BadTable,
    #[serde(rename = "E_BAD_BATCH")]
    BadBatch,
    #[serde(rename = "E_TOO_LARGE")]
    TooLarge,
    #[serde(rename = "E_BAD_BODY")]
    BadBody,
}

impl TelemetryCode {
    pub fn as_str(self) -> &'static str {
        match self {
            Self::ServerUnknown => "E_SERVER_UNKNOWN",
            Self::WrongServer => "E_WRONG_SERVER",
            Self::HistoryUnavailable => "E_HISTORY_UNAVAILABLE",
            Self::BadTable => "E_BAD_TABLE",
            Self::BadBatch => "E_BAD_BATCH",
            Self::TooLarge => "E_TOO_LARGE",
            Self::BadBody => "E_BAD_BODY",
        }
    }
}
