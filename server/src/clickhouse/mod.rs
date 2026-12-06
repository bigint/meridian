//! Owned by server-obs: the ClickHouse history is kept in, which the
//! environment names (`MERIDIAN_CLICKHOUSE_*`, set by the installer and
//! `bin/dev`). The client talks to ClickHouse's HTTP interface with `reqwest`
//! alone: every read is `FORMAT JSON` decoded through serde, every write
//! `JSONEachRow`, so `Map` columns and the SQL the explorer writes need no row
//! types of their own.
//!
//! Every value reaches ClickHouse as a query parameter (`{name:Type}` in the
//! SQL, `param_<name>` in the request, formatted by [`ToParam`]), never as
//! SQL text. Table names come only from the `TABLE_*` constants.
//!
//! Interface others use:
//! - [`Client`]: [`Client::ready`] (it answers and its tables are made),
//!   [`Client::conn`], and [`Client::query`], rows of any `DeserializeOwned`
//!   type, for history and the explorer, with [`Params`] filled by [`set`].
//! - [`Conn`], [`Retention`], the `TABLE_*` names.
//! - [`ClickHouseError::Unavailable`], and [`ClickHouseError::limit`] for
//!   a read too big for its [`Limit`]s, which pages turn into their own
//!   errors.
//!
//! Background: keeping the connection ready, in [`spawn`].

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
pub const TABLE_BUILD_LOGS: &str = "build_logs";
pub const TABLE_HTTP: &str = "http";
pub const TABLE_HOST_METRICS_1M: &str = "host_metrics_1m";
pub const TABLE_CONTAINER_METRICS_1M: &str = "container_metrics_1m";
pub const TABLE_HTTP_1M: &str = "http_1m";

/// Every table, raw first.
pub const TABLES: [&str; 8] = [
    TABLE_HOST_METRICS,
    TABLE_CONTAINER_METRICS,
    TABLE_LOGS,
    TABLE_BUILD_LOGS,
    TABLE_HTTP,
    TABLE_HOST_METRICS_1M,
    TABLE_CONTAINER_METRICS_1M,
    TABLE_HTTP_1M,
];

/// The tables rows are inserted into. The `_1m` tables are filled by
/// materialized views from these.
const RAW: [&str; 5] = [
    TABLE_HOST_METRICS,
    TABLE_CONTAINER_METRICS,
    TABLE_LOGS,
    TABLE_BUILD_LOGS,
    TABLE_HTTP,
];

#[derive(Debug, thiserror::Error)]
pub enum ClickHouseError {
    /// It isn't answering, or its tables aren't made yet.
    #[error("clickhouse unavailable")]
    Unavailable,
    /// An answer past the client's size limit.
    #[error("clickhouse: the answer is too large")]
    TooLarge,
    /// The request didn't reach ClickHouse, or the connection failed.
    #[error("can't reach ClickHouse")]
    Unreachable(#[source] reqwest::Error),
    /// The request got no answer within the client's timeout: one slow
    /// query, which says nothing of whether ClickHouse is up.
    #[error("clickhouse: no answer in time")]
    Timeout(#[source] reqwest::Error),
    /// A gateway in front of ClickHouse says it is down.
    #[error("clickhouse isn't answering: status {0}")]
    Gateway(u16),
    /// ClickHouse answered and refused: its own message, with the code
    /// name, such as `TIMEOUT_EXCEEDED`, cut to 16 KiB.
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
    #[error("clickhouse: partition {partition:?} of {table}")]
    Partition { table: String, partition: String },
}

impl ClickHouseError {
    /// The error a step's error wraps, all the way down: what decides how a
    /// page answers.
    pub fn root(&self) -> &Self {
        match self {
            Self::Step(_, inner)
            | Self::Migration(_, inner)
            | Self::Ttl(_, inner)
            | Self::Truncate(_, inner) => inner.root(),
            other => other,
        }
    }

    /// Whether it says ClickHouse can't be reached, rather than that it
    /// refused something.
    pub fn is_down(&self) -> bool {
        matches!(self.root(), Self::Unreachable(_) | Self::Gateway(_))
    }

    /// Whether it says ClickHouse isn't ready or can't be reached, rather
    /// than that it refused something: what the keeper mends by itself.
    pub(crate) fn is_unavailable(&self) -> bool {
        matches!(self.root(), Self::Unavailable) || self.is_down()
    }

    /// Whether ClickHouse took the request and refused it as bad (400):
    /// about the request, so sending it again can't help.
    pub fn is_refused(&self) -> bool {
        matches!(self.root(), Self::Refused { status: 400, .. })
    }

    /// The limit a read ran into, if that is why it failed: one of the read
    /// settings ClickHouse enforces, by the code name in its message, or
    /// the client's on an answer's size. A narrower read can get through.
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

/// A limit every read runs with, as [`ClickHouseError::limit`] finds it.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Limit {
    /// It ran past `max_execution_time`.
    Time,
    /// It needed more than `max_memory_usage`.
    Memory,
    /// It read or answered too much.
    Size,
}

impl Limit {
    /// What the read ran into, as a sentence for whoever asked; they add
    /// what to change.
    pub fn says(self) -> &'static str {
        match self {
            Self::Time => "The read ran past 15 seconds.",
            Self::Memory => "The read needed more than 1 GiB of memory.",
            Self::Size => "The read is too large.",
        }
    }
}

/// Where ClickHouse is and how to sign in.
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

/// How long history keeps data, in days: events (logs, build logs, HTTP
/// requests) and metrics.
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

/// The process's ClickHouse client. Cloning it is cheap: clones share the
/// connection and whether it is ready.
#[derive(Clone, Debug)]
pub struct Client {
    inner: Arc<Inner>,
}

#[derive(Debug)]
struct Inner {
    /// Its own HTTP client: a longer timeout than the shared one, and no
    /// redirects, which would carry the login's headers to another host.
    /// `None` only if TLS couldn't be set up, and then every request fails.
    http: Option<reqwest::Client>,
    /// Where ClickHouse is, fixed at start.
    conn: Conn,
    /// Whether it is ready. Every request reads it, for a moment; the
    /// keeper and a request that finds ClickHouse down write it.
    health: Mutex<Health>,
    /// Wakes the keeper: a request found ClickHouse down.
    kick: Notify,
    /// Whether the settings' retention is still to be applied: the tables
    /// were just made or migrated, or a change was saved while ClickHouse
    /// was unavailable. The keeper applies it once ready. Held while
    /// retention is applied, one change at a time, so the keeper's read of
    /// the settings never lands after a newer save.
    retention_pending: tokio::sync::Mutex<bool>,
}

#[derive(Debug, Default)]
struct Health {
    /// It answers and its tables are made.
    ready: bool,
    /// Whether it going down was logged since it was last ready.
    said_down: bool,
    /// Whether the database and tables were made once in this process:
    /// coming back then needs only the migrations checked.
    prepared: bool,
}

/// How long one request to ClickHouse may take in all.
const TIMEOUT: Duration = Duration::from_mins(1);

impl Client {
    /// A client for `conn`, not ready until the keeper makes it so. It makes
    /// no request.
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

    /// Whether ClickHouse answers and its tables are made. A request that
    /// finds it down flips it false, and the keeper brings it back.
    pub fn ready(&self) -> bool {
        self.health(|health| health.ready)
    }

    /// Where ClickHouse is.
    pub fn conn(&self) -> &Conn {
        &self.inner.conn
    }

    /// Runs a read-only query with the read settings and decodes its rows.
    pub async fn query<T: DeserializeOwned>(
        &self,
        sql: &str,
        params: &Params,
    ) -> Result<Vec<T>, ClickHouseError> {
        self.active()?;
        let rows = self.read_rows(self.conn(), sql, params).await;
        self.note(rows)
    }

    /// Runs a statement that returns no rows, without the read settings.
    pub async fn exec(&self, sql: &str, params: &Params) -> Result<(), ClickHouseError> {
        self.active()?;
        let done = self.run(self.conn(), sql, params).await;
        self.note(done)
    }

    /// Adds rows, newline-delimited JSON objects, to a raw table. The write
    /// is synchronous: it returns once stored, in the table and the views
    /// made from it. `token` makes a retry of the same batch a no-op in
    /// both: the same for a retry, different between batches.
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

    /// Sets each table's TTL from `retention`, on the connection in use.
    /// While ClickHouse is unavailable, or when it goes down on the way,
    /// the keeper applies the settings' retention once it is back.
    pub async fn apply_retention(&self, retention: Retention) -> Result<(), ClickHouseError> {
        let mut pending = self.inner.retention_pending.lock().await;
        self.retain_now(&mut pending, retention).await
    }

    /// [`Client::apply_retention`], for a caller holding `pending`: it stays
    /// pending only when ClickHouse was unavailable. Anything else it
    /// refused would be refused again.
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

    /// `Unavailable` while ClickHouse isn't ready.
    fn active(&self) -> Result<(), ClickHouseError> {
        if self.ready() {
            Ok(())
        } else {
            Err(ClickHouseError::Unavailable)
        }
    }

    /// Passes `result` on, marking ClickHouse down when it says it can't be
    /// reached, and waking the keeper so one lost request on a healthy
    /// ClickHouse is back at its next ping.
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

    /// Says ClickHouse is ready.
    fn mark_ready(&self) {
        self.health(|health| {
            health.ready = true;
            health.said_down = false;
        });
    }

    /// Says ClickHouse isn't answering. True for the first caller since it
    /// was last ready (or since start), who logs it: once an outage,
    /// whoever finds it.
    fn say_down(&self) -> bool {
        self.health(|health| {
            health.ready = false;
            !std::mem::replace(&mut health.said_down, true)
        })
    }
}

/// `err`'s first line, with the password taken out: what the log says. A request that didn't reach ClickHouse says why in its
/// deepest cause.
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

/// `text` with the password taken out.
pub(crate) fn scrub(text: &str, password: &str) -> String {
    if password.is_empty() {
        text.to_owned()
    } else {
        text.replace(password, "***")
    }
}
