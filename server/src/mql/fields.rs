//! What a query can read: the sources, their tables, the fields each filters
//! on, and the columns a row has. These constants are the only names that
//! reach the SQL text.

use super::lexer::Op;
use crate::clickhouse::{TABLE_BUILD_LOGS, TABLE_HTTP, TABLE_LOGS};

/// A source a query reads.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Source {
    Logs,
    BuildLogs,
    Http,
}

/// Sources that are planned and not collected yet.
const NOT_YET: [&str; 5] = ["spans", "traces", "dns", "flows", "metric"];

/// What a word that names a source names.
pub(super) enum Named {
    Source(Source),
    NotYet,
    Unknown,
}

/// How a field reads its value, and so which operators it takes.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum Kind {
    /// Text.
    Text,
    /// Text kept in capitals (method, country).
    Upper,
    /// debug, info, warn or error, in that order.
    Level,
    /// stdout or stderr.
    Stream,
    /// A service's name or id.
    Service,
    /// A server's name or id.
    Server,
    /// A deployment's id, or `#id`.
    Deployment,
    /// A container id or the start of one.
    Replica,
    /// A status code, or a class like `5xx`.
    Status,
    /// A time with a unit: `250ms`, `1.5s`.
    Duration,
    /// `@name`: an attribute of a JSON line.
    Attr,
}

const MATCHING: &[Op] = &[Op::Eq, Op::Ne, Op::Match, Op::NotMatch];
const ORDERED: &[Op] = &[Op::Eq, Op::Ne, Op::Gt, Op::Ge, Op::Lt, Op::Le];
const ALL: &[Op] = &[
    Op::Eq,
    Op::Ne,
    Op::Match,
    Op::NotMatch,
    Op::Gt,
    Op::Ge,
    Op::Lt,
    Op::Le,
];

impl Kind {
    /// The operators the kind takes, in the order messages list them.
    pub fn takes(self) -> &'static [Op] {
        match self {
            Self::Text
            | Self::Upper
            | Self::Stream
            | Self::Service
            | Self::Server
            | Self::Replica => MATCHING,
            Self::Level | Self::Attr => ALL,
            Self::Deployment | Self::Status | Self::Duration => ORDERED,
        }
    }
}

/// A name a query can filter on: the column it reads and its kind.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) struct Field {
    pub name: &'static str,
    pub col: &'static str,
    pub kind: Kind,
}

const fn field(name: &'static str, col: &'static str, kind: Kind) -> Field {
    Field { name, col, kind }
}

/// The column every `@attribute` reads from.
pub(super) const COL_ATTRIBUTES: &str = "attributes";
/// The column a project's scope filters on.
pub(super) const COL_PROJECT: &str = "project_id";

// Each source's fields, sorted by name: messages list them in this order.
const LOGS_FIELDS: &[Field] = &[
    field("deployment", "deployment_id", Kind::Deployment),
    field("level", "level", Kind::Level),
    field("replica", "replica", Kind::Replica),
    field("server", "server_id", Kind::Server),
    field("service", "service_id", Kind::Service),
    field("stream", "stream", Kind::Stream),
];

const BUILD_LOGS_FIELDS: &[Field] = &[
    field("deployment", "deployment_id", Kind::Deployment),
    field("level", "level", Kind::Level),
    field("service", "service_id", Kind::Service),
];

const HTTP_FIELDS: &[Field] = &[
    field("client_ip", "client_ip", Kind::Text),
    field("country", "country", Kind::Upper),
    field("deployment", "deployment_id", Kind::Deployment),
    field("duration", "duration_us", Kind::Duration),
    field("host", "host", Kind::Text),
    field("method", "method", Kind::Upper),
    field("path", "path", Kind::Text),
    field("replica", "replica", Kind::Replica),
    field("server", "server_id", Kind::Server),
    field("service", "service_id", Kind::Service),
    field("status", "status", Kind::Status),
];

impl Source {
    /// What `word` names as a source.
    pub(super) fn named(word: &str) -> Named {
        match word {
            "logs" => Named::Source(Self::Logs),
            "build_logs" => Named::Source(Self::BuildLogs),
            "http" => Named::Source(Self::Http),
            w if NOT_YET.contains(&w) => Named::NotYet,
            _ => Named::Unknown,
        }
    }

    /// Whether `word` is a source's name, collected or not yet.
    pub(super) fn is_name(word: &str) -> bool {
        !matches!(Self::named(word), Named::Unknown)
    }

    pub fn name(self) -> &'static str {
        match self {
            Self::Logs => "logs",
            Self::BuildLogs => "build_logs",
            Self::Http => "http",
        }
    }

    pub(super) fn table(self) -> &'static str {
        match self {
            Self::Logs => TABLE_LOGS,
            Self::BuildLogs => TABLE_BUILD_LOGS,
            Self::Http => TABLE_HTTP,
        }
    }

    pub(super) fn fields(self) -> &'static [Field] {
        match self {
            Self::Logs => LOGS_FIELDS,
            Self::BuildLogs => BUILD_LOGS_FIELDS,
            Self::Http => HTTP_FIELDS,
        }
    }

    pub(super) fn field(self, name: &str) -> Option<Field> {
        self.fields().iter().find(|f| f.name == name).copied()
    }

    /// Whether the source's rows have `@attributes`.
    pub(super) fn has_attributes(self) -> bool {
        self == Self::Logs
    }

    /// The fields for a message: sorted, then `@<attribute>` where there are
    /// attributes.
    pub(super) fn field_list(self) -> String {
        let mut names: Vec<&str> = self.fields().iter().map(|f| f.name).collect();
        if self.has_attributes() {
            names.push("@<attribute>");
        }
        names.join(", ")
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
                 rx_bytes, tx_bytes, client_ip, country, user_agent, proto, cf_ray"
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

/// The levels, least severe first.
pub(super) const LEVELS: [&str; 4] = ["debug", "info", "warn", "error"];

pub(super) const STREAMS: [&str; 2] = ["stdout", "stderr"];
