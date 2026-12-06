//! What the explorer reads: the sources, their tables and columns, and the
//! filters each takes. These constants are the only names that reach the
//! SQL text.

use crate::clickhouse::{TABLE_BUILD_LOGS, TABLE_HTTP, TABLE_LOGS};
use uuid::Uuid;

/// A source the explorer reads.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Source {
    Logs,
    BuildLogs,
    Http,
}

/// A log line's level.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Level {
    Debug,
    Info,
    Warn,
    Error,
}

impl Level {
    pub(super) fn as_str(self) -> &'static str {
        match self {
            Self::Debug => "debug",
            Self::Info => "info",
            Self::Warn => "warn",
            Self::Error => "error",
        }
    }
}

/// A log line's stream.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Stream {
    Stdout,
    Stderr,
}

impl Stream {
    pub(super) fn as_str(self) -> &'static str {
        match self {
            Self::Stdout => "stdout",
            Self::Stderr => "stderr",
        }
    }
}

/// A class of HTTP status: 2xx to 5xx.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum StatusClass {
    S2xx,
    S3xx,
    S4xx,
    S5xx,
}

impl StatusClass {
    /// The class's first status, such as 400.
    pub(super) fn low(self) -> u16 {
        match self {
            Self::S2xx => 200,
            Self::S3xx => 300,
            Self::S4xx => 400,
            Self::S5xx => 500,
        }
    }
}

/// What rows to keep: a source, and filters on it. A filter a source
/// doesn't have (a stream on build logs) keeps every row.
#[derive(Clone, Debug)]
pub struct Filters {
    pub source: Source,
    pub service: Option<Uuid>,
    pub server: Option<Uuid>,
    pub deployment: Option<Uuid>,
    /// The start of a container id; logs and http only.
    pub replica: String,
    /// Any of these levels; empty keeps every level.
    pub levels: Vec<Level>,
    pub stream: Option<Stream>,
    /// Any of these classes; empty keeps every status.
    pub status: Vec<StatusClass>,
    /// Text the message (or the request's path) holds, any case.
    pub search: String,
}

impl Source {
    pub(super) fn table(self) -> &'static str {
        match self {
            Self::Logs => TABLE_LOGS,
            Self::BuildLogs => TABLE_BUILD_LOGS,
            Self::Http => TABLE_HTTP,
        }
    }

    /// The column search words look in. Each has an n-gram index on its
    /// lowercased text in the schema, which the search's SQL is shaped for.
    pub(super) fn search_col(self) -> &'static str {
        match self {
            Self::Logs | Self::BuildLogs => "message",
            Self::Http => "path",
        }
    }

    /// What the histogram stacks by: the level, or the status class.
    pub(super) fn group(self) -> &'static str {
        match self {
            Self::Logs | Self::BuildLogs => "level",
            Self::Http => "concat(toString(intDiv(status, 100)), 'xx')",
        }
    }

    /// A row's fields, in order.
    pub fn columns(self) -> &'static [&'static str] {
        match self {
            Self::Logs => &[
                "ts",
                "level",
                "service",
                "server",
                "replica",
                "deployment",
                "stream",
                "message",
                "attributes",
            ],
            Self::BuildLogs => &["ts", "level", "service", "deployment", "message"],
            Self::Http => &[
                "ts",
                "status",
                "method",
                "host",
                "path",
                "query",
                "duration_us",
                "service",
                "server",
                "replica",
                "deployment",
                "client_ip",
                "country",
                "user_agent",
                "proto",
                "rx_bytes",
                "tx_bytes",
                "cf_ray",
                "trace",
            ],
        }
    }

    /// The columns a row is read with.
    pub(super) fn selects(self) -> &'static str {
        match self {
            Self::Logs => {
                "server_id, service_id, deployment_id, replica, stream, level, message, attributes"
            }
            Self::BuildLogs => "service_id, deployment_id, level, message",
            Self::Http => {
                "server_id, service_id, deployment_id, replica, method, host, path, query, status, duration_us, \
                 rx_bytes, tx_bytes, client_ip, country, user_agent, proto, cf_ray, trace"
            }
        }
    }

    /// The expression that tells rows with the same timestamp apart: a hash
    /// of everything else in them.
    pub(super) fn hash(self) -> &'static str {
        match self {
            Self::Logs => {
                "cityHash64(server_id, project_id, service_id, deployment_id, replica, stream, level, message, \
                 mapKeys(attributes), mapValues(attributes))"
            }
            Self::BuildLogs => "cityHash64(project_id, service_id, deployment_id, level, message)",
            Self::Http => {
                "cityHash64(server_id, project_id, service_id, deployment_id, replica, method, host, path, query, \
                 status, duration_us, rx_bytes, tx_bytes, client_ip, country, user_agent, proto, cf_ray)"
            }
        }
    }
}
