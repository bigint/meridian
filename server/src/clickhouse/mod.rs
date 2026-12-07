//! Every value goes to ClickHouse as a query parameter, never as SQL text.

mod keeper;
mod schema;
mod stats;

use std::collections::BTreeMap;
use std::fmt;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use bytes::Bytes;
use clickhouse::error::Error as Driver;
use clickhouse::{RowOwned, RowRead};
use meridian_proto::runtime::report;
use serde_json::Value as Json;
use tokio::sync::Notify;

pub use self::keeper::spawn;
pub use self::schema::kept_days;
use crate::config::ClickHouseConfig;

pub const TABLE_HOST_METRICS: &str = "host_metrics";
pub const TABLE_CONTAINER_METRICS: &str = "container_metrics";
pub const TABLE_LOGS: &str = "logs";
pub const TABLE_HTTP: &str = "http";
pub const TABLE_HOST_METRICS_1M: &str = "host_metrics_1m";
pub const TABLE_CONTAINER_METRICS_1M: &str = "container_metrics_1m";
pub const TABLE_HTTP_1M: &str = "http_1m";
pub const TABLE_HTTP_SPLIT_1M: &str = "http_split_1m";

pub const TABLES: [&str; 8] = [
    TABLE_HOST_METRICS,
    TABLE_CONTAINER_METRICS,
    TABLE_LOGS,
    TABLE_HTTP,
    TABLE_HOST_METRICS_1M,
    TABLE_CONTAINER_METRICS_1M,
    TABLE_HTTP_1M,
    TABLE_HTTP_SPLIT_1M,
];

/// The `_1m` tables are filled from these by materialized views.
const RAW: [&str; 4] = [
    TABLE_HOST_METRICS,
    TABLE_CONTAINER_METRICS,
    TABLE_LOGS,
    TABLE_HTTP,
];

/// Past a limit is refused, not cut, so a chart never shows a part as the whole.
const READ_SETTINGS: [(&str, &str); 6] = [
    ("readonly", "2"),
    ("max_execution_time", "15"),
    ("max_memory_usage", "1073741824"),
    ("max_result_rows", "100000"),
    ("max_result_bytes", "67108864"),
    ("result_overflow_mode", "throw"),
];

const TIMEOUT: Duration = Duration::from_mins(1);

/// Query parameters, read in the SQL as `{name:Type}`.
pub type Params = BTreeMap<String, Json>;

pub fn set(params: &mut Params, name: &str, value: impl Into<Json>) {
    params.insert(name.to_owned(), value.into());
}

#[derive(Debug, thiserror::Error)]
pub enum ClickHouseError {
    #[error("clickhouse unavailable")]
    Unavailable,
    #[error("can't reach ClickHouse")]
    Unreachable(#[source] Driver),
    /// One slow query: says nothing of whether ClickHouse is up.
    #[error("clickhouse: no answer in time")]
    Timeout,
    #[error("clickhouse: {0}")]
    Refused(String),
    #[error("clickhouse")]
    Other(#[source] Driver),
    #[error("clickhouse: {0:?} is not a table to insert into")]
    NotRaw(String),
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

impl From<Driver> for ClickHouseError {
    fn from(err: Driver) -> Self {
        match err {
            Driver::BadResponse(message) if message.contains("DB::Exception") => {
                Self::Refused(message)
            }
            // Without ClickHouse's own exception, the answer came from a proxy in front of it.
            Driver::Network(_) | Driver::BadResponse(_) => Self::Unreachable(err),
            Driver::TimedOut => Self::Timeout,
            err => Self::Other(err),
        }
    }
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
        matches!(self.root(), Self::Unreachable(_))
    }

    pub(crate) fn is_unavailable(&self) -> bool {
        matches!(self.root(), Self::Unavailable) || self.is_down()
    }

    /// ClickHouse refused the rows themselves, so sending them again can't help.
    pub fn is_refused(&self) -> bool {
        self.says(&[
            "CANNOT_PARSE",
            "INCORRECT_DATA",
            "TYPE_MISMATCH",
            "OUT_OF_RANGE",
        ])
    }

    pub fn limit(&self) -> Option<Limit> {
        if self.says(&["TIMEOUT_EXCEEDED"]) {
            Some(Limit::Time)
        } else if self.says(&["MEMORY_LIMIT_EXCEEDED"]) {
            Some(Limit::Memory)
        } else if self.says(&[
            "TOO_MANY_ROWS",
            "TOO_MANY_BYTES",
            "QUERY_IS_TOO_LARGE",
            "TOO_DEEP",
            "TOO_BIG_AST",
            "TOO_LARGE",
        ]) {
            Some(Limit::Size)
        } else {
            None
        }
    }

    /// ClickHouse's exception names its code, such as `(TIMEOUT_EXCEEDED)`.
    fn says(&self, codes: &[&str]) -> bool {
        matches!(self.root(), Self::Refused(message) if codes.iter().any(|code| message.contains(code)))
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
    db: clickhouse::Client,
    /// Names no database, for before it exists.
    bare: clickhouse::Client,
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

impl Client {
    /// Meridian sends times without a zone, so they are read and written as UTC.
    pub fn new(conn: Conn) -> Self {
        let mut bare = clickhouse::Client::default()
            .with_url(&conn.url)
            .with_setting("session_timezone", "UTC");
        if !conn.user.is_empty() {
            bare = bare.with_user(&conn.user);
        }
        if !conn.password.is_empty() {
            bare = bare.with_password(&conn.password);
        }
        let db = bare.clone().with_database(&conn.database);
        Self {
            inner: Arc::new(Inner {
                db,
                bare,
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

    pub async fn query<T: RowOwned + RowRead>(
        &self,
        sql: &str,
        params: &Params,
    ) -> Result<Vec<T>, ClickHouseError> {
        self.active()?;
        let rows = read(&self.inner.db, sql, params).await;
        self.note(rows)
    }

    pub async fn exec(&self, sql: &str, params: &Params) -> Result<(), ClickHouseError> {
        self.active()?;
        let done = run(&self.inner.db, sql, params).await;
        self.note(done)
    }

    /// `token` makes a retry of the same batch a no-op. Unknown fields are
    /// skipped, so a newer agent doesn't break an older Meridian.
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
        let mut insert = self
            .inner
            .db
            .insert_formatted_with(format!("INSERT INTO {table} FORMAT JSONEachRow"))
            .with_setting("async_insert", "0")
            .with_setting("deduplicate_blocks_in_dependent_materialized_views", "1")
            .with_setting("insert_deduplication_token", token)
            .with_setting("input_format_skip_unknown_fields", "1");
        let done = timed(async {
            insert.send(rows).await?;
            insert.end().await
        })
        .await;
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
            Ok(()) => self.note(self.retain(retention).await),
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

fn prepared(ch: &clickhouse::Client, sql: &str, params: &Params) -> clickhouse::query::Query {
    params
        .iter()
        .fold(ch.query_raw(sql), |query, (name, value)| {
            query.param(name, value)
        })
}

async fn read<T: RowOwned + RowRead>(
    ch: &clickhouse::Client,
    sql: &str,
    params: &Params,
) -> Result<Vec<T>, ClickHouseError> {
    let query = READ_SETTINGS
        .iter()
        .fold(prepared(ch, sql, params), |query, (name, value)| {
            query.with_setting(*name, *value)
        });
    timed(query.fetch_all()).await
}

async fn run(ch: &clickhouse::Client, sql: &str, params: &Params) -> Result<(), ClickHouseError> {
    timed(prepared(ch, sql, params).execute()).await
}

async fn timed<T>(work: impl Future<Output = Result<T, Driver>>) -> Result<T, ClickHouseError> {
    tokio::time::timeout(TIMEOUT, work)
        .await
        .map_err(|_| ClickHouseError::Timeout)?
        .map_err(ClickHouseError::from)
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
