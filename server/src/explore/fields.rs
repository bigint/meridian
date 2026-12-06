//! What the explorer reads: each source's table and columns, and the values
//! its filters match. These constants are the only names that reach the
//! SQL text.

use crate::api::model::{QueryLevel, QuerySource, QueryStatus, QueryStream};
use crate::clickhouse::{TABLE_BUILD_LOGS, TABLE_HTTP, TABLE_LOGS};

impl QueryLevel {
    pub(super) fn as_str(self) -> &'static str {
        match self {
            Self::Debug => "debug",
            Self::Info => "info",
            Self::Warn => "warn",
            Self::Error => "error",
        }
    }
}

impl QueryStream {
    pub(super) fn as_str(self) -> &'static str {
        match self {
            Self::Stdout => "stdout",
            Self::Stderr => "stderr",
        }
    }
}

impl QueryStatus {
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

impl QuerySource {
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
