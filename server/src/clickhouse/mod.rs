//! Every value goes to ClickHouse as a query parameter, never as SQL text.

mod keeper;
mod params;
mod schema;
mod stats;
mod transport;

use std::fmt;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use bytes::Bytes;
use meridian_proto::runtime::report;
use serde::de::DeserializeOwned;
use tokio::sync::Notify;

pub use self::keeper::spawn;
pub use self::params::{Params, ToParam, set};
pub use self::schema::kept_days;
use crate::config::ClickHouseConfig;

pub const TABLE_HOST_METRICS: &str = "host_metrics";
pub const TABLE_CONTAINER_METRICS: &str = "container_metrics";
pub const TABLE_LOGS: &str = "logs";
pub const TABLE_HTTP: &str = "http";
pub const TABLE_HOST_METRICS_1M: &str = "host_metrics_1m";
pub const TABLE_CONTAINER_METRICS_1M: &str = "container_metrics_1m";
pub const TABLE_HTTP_1M: &str = "http_1m";

pub const TABLES: [&str; 7] = [
    TABLE_HOST_METRICS,
    TABLE_CONTAINER_METRICS,
    TABLE_LOGS,
    TABLE_HTTP,
    TABLE_HOST_METRICS_1M,
    TABLE_CONTAINER_METRICS_1M,
    TABLE_HTTP_1M,
];

/// The `_1m` tables are filled from these by materialized views.
const RAW: [&str; 4] = [
    TABLE_HOST_METRICS,
    TABLE_CONTAINER_METRICS,
    TABLE_LOGS,
    TABLE_HTTP,
];

#[derive(Debug, thiserror::Error)]
pub enum ClickHouseError {
    #[error("clickhouse unavailable")]
    Unavailable,
    #[error("clickhouse: the answer is too large")]
    TooLarge,
    #[error("can't reach ClickHouse")]
    Unreachable(#[source] reqwest::Error),
    /// One slow query: says nothing of whether ClickHouse is up.
    #[error("clickhouse: no answer in time")]
    Timeout(#[source] reqwest::Error),
    #[error("clickhouse isn't answering: status {0}")]
    Gateway(u16),
    #[error("clickhouse: status {status}: {message}")]
    Refused { status: u16, message: String },
    #[error("clickhouse: read the answer")]
    Read(#[source] reqwest::Error),
    #[error("clickhouse: decode the rows")]
    Decode(#[source] serde_json::Error),
    #[error("clickhouse: {0:?} isn't a URL")]
    BadUrl(String),
    #[error("clickhouse: {0:?} is not a table to insert into")]
    NotRaw(String),
    #[error("clickhouse: the HTTP client couldn't be made")]
    NoClient,
    #[error("retention must be at least a day")]
    Retention,
    #[error("{0}")]
    Step(&'static str, #[source] Box<ClickHouseError>),
    #[error("migration {0}")]
    Migration(&'static str, #[source] Box<ClickHouseError>),
    #[error("set the TTL of {0}")]
    Ttl(&'static str, #[source] Box<ClickHouseError>),
    #[error("truncate {0}")]
    Truncate(&'static str, #[source] Box<ClickHouseError>),
}

impl ClickHouseError {
    pub fn root(&self) -> &Self {
        match self {
            Self::Step(_, inner)
            | Self::Migration(_, inner)
            | Self::Ttl(_, inner)
            | Self::Truncate(_, inner) => inner.root(),
            other => other,
        }
    }

    pub fn is_down(&self) -> bool {
        matches!(self.root(), Self::Unreachable(_) | Self::Gateway(_))
    }

    pub(crate) fn is_unavailable(&self) -> bool {
        matches!(self.root(), Self::Unavailable) || self.is_down()
    }

    pub fn is_refused(&self) -> bool {
        matches!(self.root(), Self::Refused { status: 400, .. })
    }

    pub fn limit(&self) -> Option<Limit> {
        let message = match self.root() {
            Self::TooLarge => return Some(Limit::Size),
            Self::Refused { message, .. } => message,
            _ => return None,
        };
        let has = |code: &str| message.contains(code);
        if has("TIMEOUT_EXCEEDED") {
            Some(Limit::Time)
        } else if has("MEMORY_LIMIT_EXCEEDED") {
            Some(Limit::Memory)
        } else if [
            "TOO_MANY_ROWS",
            "TOO_MANY_BYTES",
            "QUERY_IS_TOO_LARGE",
            "TOO_DEEP",
            "TOO_BIG_AST",
            "TOO_LARGE",
        ]
        .into_iter()
        .any(has)
        {
            Some(Limit::Size)
        } else {
            None
        }
    }

    fn within(self, step: &'static str) -> Self {
        Self::Step(step, Box::new(self))
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Limit {
    Time,
    Memory,
    Size,
}

impl Limit {
    pub fn says(self) -> &'static str {
        match self {
            Self::Time => "The read ran past 15 seconds.",
            Self::Memory => "The read needed more than 1 GiB of memory.",
            Self::Size => "The read is too large.",
        }
    }
}

#[derive(Clone, Default, PartialEq, Eq)]
pub struct Conn {
    pub url: String,
    pub user: String,
    pub password: String,
    pub database: String,
}

impl From<&ClickHouseConfig> for Conn {
    fn from(given: &ClickHouseConfig) -> Self {
        Self {
            url: given.url.clone(),
            user: given.user.clone(),
            password: given.password.clone(),
            database: given.database.clone(),
        }
    }
}

impl fmt::Debug for Conn {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Conn")
            .field("url", &self.url)
            .field("user", &self.user)
            .field("database", &self.database)
            .finish_non_exhaustive()
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Retention {
    pub event_days: i64,
    pub metrics_days: i64,
}

impl Default for Retention {
    fn default() -> Self {
        Self {
            event_days: 14,
            metrics_days: 90,
        }
    }
}

/// Cloning is cheap: clones share the connection and its readiness.
#[derive(Clone, Debug)]
pub struct Client {
    inner: Arc<Inner>,
}

#[derive(Debug)]
struct Inner {
    /// No redirects: they would carry the login headers to another host.
    http: Option<reqwest::Client>,
    conn: Conn,
    health: Mutex<Health>,
    kick: Notify,
    /// Held while applying, so the keeper's settings read never lands after a newer save.
    retention_pending: tokio::sync::Mutex<bool>,
}

#[derive(Debug, Default)]
struct Health {
    ready: bool,
    said_down: bool,
    prepared: bool,
}

const TIMEOUT: Duration = Duration::from_mins(1);

impl Client {
    pub fn new(conn: Conn) -> Self {
        let http = reqwest::Client::builder()
            .timeout(TIMEOUT)
            .redirect(reqwest::redirect::Policy::none())
            .build()
            .inspect_err(|err| {
                tracing::error!(error = report(err), "ClickHouse: make the HTTP client");
            })
            .ok();
        Self {
            inner: Arc::new(Inner {
                http,
                conn,
                health: Mutex::new(Health::default()),
                kick: Notify::new(),
                retention_pending: tokio::sync::Mutex::new(false),
            }),
        }
    }

    pub fn ready(&self) -> bool {
        self.health(|health| health.ready)
    }

    pub fn conn(&self) -> &Conn {
        &self.inner.conn
    }

    pub async fn query<T: DeserializeOwned>(
        &self,
        sql: &str,
        params: &Params,
    ) -> Result<Vec<T>, ClickHouseError> {
        self.active()?;
        let rows = self.read_rows(self.conn(), sql, params).await;
        self.note(rows)
    }

    pub async fn exec(&self, sql: &str, params: &Params) -> Result<(), ClickHouseError> {
        self.active()?;
        let done = self.run(self.conn(), sql, params).await;
        self.note(done)
    }

    /// `token` makes a retry of the same batch a no-op.
    pub async fn insert(
        &self,
        table: &str,
        token: &str,
        rows: Bytes,
    ) -> Result<(), ClickHouseError> {
        if !RAW.contains(&table) {
            return Err(ClickHouseError::NotRaw(table.to_owned()));
        }
        self.active()?;
        let done = self.put_rows(self.conn(), table, token, rows).await;
        self.note(done)
    }

    pub async fn apply_retention(&self, retention: Retention) -> Result<(), ClickHouseError> {
        let mut pending = self.inner.retention_pending.lock().await;
        self.retain_now(&mut pending, retention).await
    }

    async fn retain_now(
        &self,
        pending: &mut bool,
        retention: Retention,
    ) -> Result<(), ClickHouseError> {
        let done = match self.active() {
            Ok(()) => self.note(self.retain(self.conn(), retention).await),
            Err(err) => Err(err),
        };
        *pending = done.as_ref().is_err_and(ClickHouseError::is_unavailable);
        done
    }

    fn active(&self) -> Result<(), ClickHouseError> {
        if self.ready() {
            Ok(())
        } else {
            Err(ClickHouseError::Unavailable)
        }
    }

    fn note<T>(&self, result: Result<T, ClickHouseError>) -> Result<T, ClickHouseError> {
        if let Err(err) = &result
            && err.is_down()
            && self.say_down()
        {
            tracing::warn!(
                error = report(err),
                "ClickHouse isn't answering; history is unavailable"
            );
            self.inner.kick.notify_one();
        }
        result
    }

    fn health<T>(&self, f: impl FnOnce(&mut Health) -> T) -> T {
        f(&mut self
            .inner
            .health
            .lock()
            .unwrap_or_else(PoisonError::into_inner))
    }

    fn mark_ready(&self) {
        self.health(|health| {
            health.ready = true;
            health.said_down = false;
        });
    }

    /// True only for the first caller per outage, who logs it.
    fn say_down(&self) -> bool {
        self.health(|health| {
            health.ready = false;
            !std::mem::replace(&mut health.said_down, true)
        })
    }
}

pub(crate) fn first_line(err: &ClickHouseError, password: &str) -> String {
    let message = match err.root() {
        ClickHouseError::Unreachable(cause) => {
            let mut root: &dyn std::error::Error = cause;
            while let Some(next) = root.source() {
                root = next;
            }
            format!("can't reach ClickHouse: {root}")
        }
        _ => report(err),
    };
    scrub(message.lines().next().unwrap_or_default(), password)
}

pub(crate) fn scrub(text: &str, password: &str) -> String {
    if password.is_empty() {
        text.to_owned()
    } else {
        text.replace(password, "***")
    }
}
