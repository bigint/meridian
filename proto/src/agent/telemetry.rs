//! `POST /agent/telemetry?table=<table>`: rows for Meridian's history, which
//! the agent collects only while Meridian's answer to its snapshots says
//! [`collect`](super::snapshot::SnapshotAnswer::collect).
//!
//! A batch is one table's rows as NDJSON (one JSON object a line), gzipped
//! (`Content-Encoding: gzip`, `Content-Type: application/x-ndjson`), with a
//! batch id in [`BATCH_HEADER`] that stays the same on every retry, so a
//! retry Meridian already took is a no-op, and the snapshot's machine id in
//! [`MACHINE_HEADER`]. Meridian answers:
//!
//! - 204: taken; [`SKIPPED_HEADER`] counts rows it skipped as invalid.
//! - 409 [`TelemetryCode::HistoryOff`]: stop collecting until a snapshot's
//!   answer asks again.
//! - 429, or 503 with `Retry-After`: send the same batch again later.
//! - 401, 403 or 404: a setup problem, not bad rows; retry.
//! - any other 4xx: the batch is refused; drop it.
//!
//! Refusals carry a [`TelemetryRefusal`].

use std::fmt;
use std::str::FromStr;

use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};
use time::OffsetDateTime;

/// Where the agent posts telemetry; the table goes in `?table=`.
pub const TELEMETRY_PATH: &str = "/agent/telemetry";

/// The batch id: up to [`MAX_BATCH_ID_BYTES`] letters, digits, `-` and `_`.
pub const BATCH_HEADER: &str = "X-Meridian-Batch";
/// The machine id the agent's snapshots carry, so a fleet token's rows land
/// on the right server.
pub const MACHINE_HEADER: &str = "X-Meridian-Machine";
/// On a 204, how many rows Meridian skipped as invalid.
pub const SKIPPED_HEADER: &str = "X-Meridian-Skipped";
/// The content type of a batch, before gzip.
pub const NDJSON_CONTENT_TYPE: &str = "application/x-ndjson";

/// The longest batch id Meridian takes.
pub const MAX_BATCH_ID_BYTES: usize = 64;
/// The largest batch Meridian reads, compressed or not.
pub const MAX_TELEMETRY_BYTES: usize = 8 << 20;

/// A table of Meridian's history, as `?table=` names it. Variants are in
/// the order of their names, as Go sorts a map's keys.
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

/// A `?table=` that names no table.
#[derive(Debug, thiserror::Error)]
#[error("unknown telemetry table {0:?}")]
pub struct UnknownTable(pub String);

impl FromStr for Table {
    type Err = UnknownTable;

    fn from_str(s: &str) -> Result<Self, Self::Err> {
        Self::ALL
            .into_iter()
            .find(|table| table.as_str() == s)
            .ok_or_else(|| UnknownTable(s.to_owned()))
    }
}

/// A row of one table.
pub trait Row: Serialize + DeserializeOwned {
    const TABLE: Table;
}

/// The Meridian ids a container carries in its labels. Containers started
/// before Kaji set them carry only `service=svc-<id>`: then the project and
/// deployment are 0, and Meridian fills in the project.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Ids {
    pub project: i64,
    pub service: i64,
    pub deployment: i64,
}

/// One host sample, every 10 seconds. Rates are over that window.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct HostRow {
    #[serde(with = "time::serde::rfc3339")]
    pub ts: OffsetDateTime,
    /// CPU in use, in cores.
    pub cpu_cores: f64,
    pub cores: u32,
    pub mem_used: u64,
    pub mem_total: u64,
    pub load1: f64,
    /// Bytes used on the host's disk; none when unknown.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub disk_used: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub disk_total: Option<u64>,
    /// Bytes a second received, over every interface but loopback.
    pub net_rx: u64,
    pub net_tx: u64,
}

impl Row for HostRow {
    const TABLE: Table = Table::HostMetrics;
}

/// One service container's sample, every 10 seconds. Rates are over that
/// window.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct ContainerRow {
    #[serde(with = "time::serde::rfc3339")]
    pub ts: OffsetDateTime,
    /// The full container id.
    pub container: String,
    #[serde(flatten)]
    pub ids: Ids,
    pub cpu_cores: f64,
    /// Its CPU limit in cores; 0 when unlimited.
    pub cpu_limit: f64,
    pub mem_used: u64,
    pub mem_limit: u64,
    /// Bytes a second.
    pub net_rx: u64,
    pub net_tx: u64,
    pub disk_read: u64,
    pub disk_write: u64,
}

impl Row for ContainerRow {
    const TABLE: Table = Table::ContainerMetrics;
}

/// One line a service container logged.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct LogRow {
    /// When Docker stamped the line.
    #[serde(with = "time::serde::rfc3339")]
    pub ts: OffsetDateTime,
    pub container: String,
    #[serde(flatten)]
    pub ids: Ids,
    pub stream: LogStream,
    /// The line: valid UTF-8, at most
    /// [`MAX_MESSAGE_BYTES`](super::line::MAX_MESSAGE_BYTES) with an ellipsis.
    pub message: String,
}

impl Row for LogRow {
    const TABLE: Table = Table::Logs;
}

/// Which of a container's streams a line came from.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum LogStream {
    Stdout,
    Stderr,
}

/// One request Torii proxied to a service container on this server, from
/// Torii's access log.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct HttpRow {
    #[serde(with = "time::serde::rfc3339")]
    pub ts: OffsetDateTime,
    /// The container that served the request.
    pub container: String,
    #[serde(flatten)]
    pub ids: Ids,
    pub method: String,
    pub host: String,
    pub path: String,
    pub query: String,
    pub status: u16,
    pub duration_us: u64,
    /// Request body bytes.
    pub rx_bytes: u64,
    /// Response body bytes.
    pub tx_bytes: u64,
    pub client_ip: String,
    pub country: String,
    pub user_agent: String,
    pub proto: String,
    pub cf_ray: String,
}

impl Row for HttpRow {
    const TABLE: Table = Table::Http;
}

/// How one table's shipping is going: an entry of a snapshot's `collect`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct SourceHealth {
    /// When Meridian last took a batch; null before the first.
    #[serde(with = "time::serde::rfc3339::option")]
    pub last_batch_at: Option<OffsetDateTime>,
    /// Rows dropped in the last hour.
    pub rows_dropped_1h: u64,
    /// What last went wrong; empty since the last batch went through.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub last_error: String,
}

/// The body of a refused batch.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub struct TelemetryRefusal {
    pub code: TelemetryCode,
}

/// Why Meridian refused a batch.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
pub enum TelemetryCode {
    /// 503: no server is known for this sender yet; its next snapshot
    /// registers it.
    #[serde(rename = "E_SERVER_UNKNOWN")]
    ServerUnknown,
    /// 403: the machine is another server's, or its server was deleted.
    #[serde(rename = "E_WRONG_SERVER")]
    WrongServer,
    /// 409: Meridian's history is off.
    #[serde(rename = "E_HISTORY_OFF")]
    HistoryOff,
    /// 503: the history store is down for now.
    #[serde(rename = "E_HISTORY_UNAVAILABLE")]
    HistoryUnavailable,
    /// 400: `?table=` names no table.
    #[serde(rename = "E_BAD_TABLE")]
    BadTable,
    /// 400: the batch id is missing or malformed.
    #[serde(rename = "E_BAD_BATCH")]
    BadBatch,
    /// 413: the batch is over [`MAX_TELEMETRY_BYTES`].
    #[serde(rename = "E_TOO_LARGE")]
    TooLarge,
    /// 400: the body isn't gzipped NDJSON, or the store refused its rows.
    #[serde(rename = "E_BAD_BODY")]
    BadBody,
}

impl TelemetryCode {
    pub fn as_str(self) -> &'static str {
        match self {
            Self::ServerUnknown => "E_SERVER_UNKNOWN",
            Self::WrongServer => "E_WRONG_SERVER",
            Self::HistoryOff => "E_HISTORY_OFF",
            Self::HistoryUnavailable => "E_HISTORY_UNAVAILABLE",
            Self::BadTable => "E_BAD_TABLE",
            Self::BadBatch => "E_BAD_BATCH",
            Self::TooLarge => "E_TOO_LARGE",
            Self::BadBody => "E_BAD_BODY",
        }
    }
}

impl fmt::Display for TelemetryCode {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.as_str())
    }
}
