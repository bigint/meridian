//! Owned by server-obs: the ClickHouse history is kept in, which Meridian is
//! given (Settings, or the `MERIDIAN_CLICKHOUSE_*` dev seed) and serves
//! without. The client talks to ClickHouse's HTTP interface with `reqwest`
//! alone: every read is `FORMAT JSON` decoded through serde, every write
//! `JSONEachRow`, so `Map` columns and the SQL MQL compiles need no row
//! types of their own.
//!
//! Every value reaches ClickHouse as a query parameter (`{name:Type}` in the
//! SQL, `param_<name>` in the request, formatted by [`ToParam`]), never as
//! SQL text. Table names come only from the `TABLE_*` constants.
//!
//! The connection has a generation that moves whenever it is set or
//! forgotten, so a ping or a failed request about an older connection never
//! marks the current one ready or down.
//!
//! Interface others use:
//! - [`Client`]: [`Client::connected`] (a connection is set: agents collect
//!   telemetry), [`Client::ready`] (it answers), [`Client::conn`],
//!   [`Client::use_conn`], [`Client::disconnect`], and [`Client::query`],
//!   rows of any `DeserializeOwned` type, for history and MQL, with
//!   [`Params`] filled by [`set`].
//! - [`Conn`], [`Retention`], the `TABLE_*` names.
//! - [`ClickHouseError::NotConnected`], [`ClickHouseError::Unavailable`] and
//!   [`ClickHouseError::TooLarge`], which pages turn into their own errors.
//!
//! Background: connect-and-retry and the dev seed, in [`spawn`].

mod keeper;
mod params;
mod schema;
mod stats;
mod transport;

use std::fmt;
use std::sync::{Arc, PoisonError, RwLock};
use std::time::Duration;

use bytes::Bytes;
use serde::Deserialize;
use serde::de::DeserializeOwned;
use tokio::sync::{Mutex, MutexGuard, Notify};

pub use self::keeper::spawn;
pub use self::params::{Params, ToParam, set};
pub use self::stats::TableStats;
use crate::report::report;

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
    /// No connection is set.
    #[error("clickhouse not connected")]
    NotConnected,
    /// A connection is set and it isn't answering.
    #[error("clickhouse unavailable")]
    Unavailable,
    /// An answer past the client's size limit.
    #[error("clickhouse: the answer is too large")]
    TooLarge,
    /// The request didn't reach ClickHouse, or got no answer.
    #[error("can't reach ClickHouse")]
    Unreachable(#[source] reqwest::Error),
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
    #[error("clickhouse: no version")]
    NoVersion,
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

    /// Whether ClickHouse took the request and refused it as bad (400):
    /// about the request, so sending it again can't help.
    pub fn is_refused(&self) -> bool {
        matches!(self.root(), Self::Refused { status: 400, .. })
    }

    fn within(self, step: &'static str) -> Self {
        Self::Step(step, Box::new(self))
    }
}

/// ClickHouse refused a connection: the first line of why, without the
/// password. The Settings form shows it under "connection".
#[derive(Debug, thiserror::Error)]
#[error("{0}")]
pub struct ConnectError(pub String);

/// Where ClickHouse is and how to sign in.
#[derive(Clone, Default, PartialEq, Eq)]
pub struct Conn {
    pub url: String,
    pub user: String,
    pub password: String,
    pub database: String,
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
/// connection.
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
    /// The connection. A lock, not a channel: every request reads it, for a
    /// moment, and only connecting, disconnecting and the keeper write it.
    slot: RwLock<Slot>,
    /// Wakes the keeper: a connection was set, or a request found it down.
    kick: Notify,
    /// Held while the connection is changed through Settings, so what is
    /// saved is what is in use.
    changing: Mutex<()>,
}

/// The connection, its generation and whether it is ready. The ready flag
/// only changes with the generation in hand, so it never says ready for a
/// connection that isn't the one set.
#[derive(Debug, Default)]
struct Slot {
    conn: Option<Conn>,
    generation: u64,
    ready: bool,
    /// Whether it going down was logged since it was last ready (or set).
    said_down: bool,
}

/// How long one request to ClickHouse may take in all.
const TIMEOUT: Duration = Duration::from_mins(1);

impl Default for Client {
    fn default() -> Self {
        Self::new()
    }
}

impl Client {
    /// A client with no connection: [`Client::use_conn`] or
    /// [`Client::connect`] sets one, and the keeper keeps it ready. It makes
    /// no request.
    pub fn new() -> Self {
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
                slot: RwLock::new(Slot::default()),
                kick: Notify::new(),
                changing: Mutex::new(()),
            }),
        }
    }

    /// Whether a connection is set, answering or not.
    pub fn connected(&self) -> bool {
        self.read(|slot| slot.conn.is_some())
    }

    /// Whether the connection answers and its tables are made. A request
    /// that finds it down flips it false, and the keeper brings it back.
    pub fn ready(&self) -> bool {
        self.read(|slot| slot.conn.is_some() && slot.ready)
    }

    /// The connection set, if any.
    pub fn conn(&self) -> Option<Conn> {
        self.read(|slot| slot.conn.clone())
    }

    /// Sets a saved connection without testing it; the keeper brings it
    /// ready in the background.
    pub fn use_conn(&self, conn: Conn) {
        self.swap(Some(conn), false);
        self.inner.kick.notify_one();
    }

    /// Forgets the connection. What it stored stays in ClickHouse.
    pub fn disconnect(&self) {
        self.swap(None, false);
    }

    /// Waits for, then holds, the right to change the connection through
    /// Settings: one change at a time.
    pub async fn changing(&self) -> MutexGuard<'_, ()> {
        self.inner.changing.lock().await
    }

    /// Tests `conn` and, if it works, makes it the connection, ready: it
    /// reads the version with the login, makes the database when it isn't
    /// there, makes the tables and applies `retention`. A failure leaves the
    /// connection as it was. Returns ClickHouse's version.
    pub async fn connect(&self, conn: Conn, retention: Retention) -> Result<String, ConnectError> {
        match self.prepare_new(&conn, retention).await {
            Ok(version) => {
                tracing::info!(version, database = conn.database, "ClickHouse is ready");
                self.swap(Some(conn), true);
                Ok(version)
            }
            Err(err) => Err(ConnectError(first_line(&err, &conn.password))),
        }
    }

    async fn prepare_new(
        &self,
        conn: &Conn,
        retention: Retention,
    ) -> Result<String, ClickHouseError> {
        #[derive(Deserialize)]
        struct Version {
            version: String,
        }
        #[derive(Deserialize)]
        struct Count {
            n: u64,
        }
        // Before the database is known to exist, requests name none.
        let bare = Conn {
            database: String::new(),
            ..conn.clone()
        };
        let version = self
            .read_rows::<Version>(&bare, "SELECT version() AS version", &Params::new())
            .await?
            .into_iter()
            .next()
            .ok_or(ClickHouseError::NoVersion)?
            .version;
        let mut db = Params::new();
        set(&mut db, "db", conn.database.as_str());
        if let Err(err) = self
            .run(&bare, "CREATE DATABASE IF NOT EXISTS {db:Identifier}", &db)
            .await
        {
            // A login that can't create it is fine when it is there.
            let there = self
                .read_rows::<Count>(
                    &bare,
                    "SELECT count() AS n FROM system.databases WHERE name = {db:String}",
                    &db,
                )
                .await
                .is_ok_and(|rows| rows.first().is_some_and(|c| c.n > 0));
            if !there {
                return Err(err);
            }
        }
        self.migrate(conn).await?;
        self.retain(conn, retention).await?;
        Ok(version)
    }

    /// Runs a read-only query with the read settings and decodes its rows.
    pub async fn query<T: DeserializeOwned>(
        &self,
        sql: &str,
        params: &Params,
    ) -> Result<Vec<T>, ClickHouseError> {
        let (conn, generation) = self.active()?;
        let rows = self.read_rows(&conn, sql, params).await;
        self.note(generation, rows)
    }

    /// Runs a statement that returns no rows, without the read settings.
    pub async fn exec(&self, sql: &str, params: &Params) -> Result<(), ClickHouseError> {
        let (conn, generation) = self.active()?;
        let done = self.run(&conn, sql, params).await;
        self.note(generation, done)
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
        let (conn, generation) = self.active()?;
        let done = self.put_rows(&conn, table, token, rows).await;
        self.note(generation, done)
    }

    /// Sets each table's TTL from `retention`, on the connection in use.
    pub async fn apply_retention(&self, retention: Retention) -> Result<(), ClickHouseError> {
        let (conn, generation) = self.active()?;
        let done = self.retain(&conn, retention).await;
        self.note(generation, done)
    }

    /// The connection to use and its generation: `NotConnected` without one,
    /// `Unavailable` while it isn't ready.
    fn active(&self) -> Result<(Conn, u64), ClickHouseError> {
        self.read(|slot| match (&slot.conn, slot.ready) {
            (None, _) => Err(ClickHouseError::NotConnected),
            (Some(_), false) => Err(ClickHouseError::Unavailable),
            (Some(conn), true) => Ok((conn.clone(), slot.generation)),
        })
    }

    /// Passes `result` on, marking the connection of `generation` down when
    /// it says ClickHouse can't be reached, and waking the keeper so one
    /// lost request on a healthy ClickHouse is back at its next ping.
    fn note<T>(
        &self,
        generation: u64,
        result: Result<T, ClickHouseError>,
    ) -> Result<T, ClickHouseError> {
        if let Err(err) = &result
            && err.is_down()
            && self.say_down(generation)
        {
            tracing::warn!(
                error = report(err),
                "ClickHouse isn't answering; history is unavailable"
            );
            self.inner.kick.notify_one();
        }
        result
    }

    fn read<T>(&self, f: impl FnOnce(&Slot) -> T) -> T {
        f(&self
            .inner
            .slot
            .read()
            .unwrap_or_else(PoisonError::into_inner))
    }

    fn write<T>(&self, f: impl FnOnce(&mut Slot) -> T) -> T {
        f(&mut self
            .inner
            .slot
            .write()
            .unwrap_or_else(PoisonError::into_inner))
    }

    /// Makes `conn` the connection, a new generation, ready or not.
    fn swap(&self, conn: Option<Conn>, ready: bool) {
        self.write(|slot| {
            slot.conn = conn;
            slot.generation += 1;
            slot.ready = ready;
            slot.said_down = false;
        });
    }

    /// Says the connection of `generation` is ready, if it is still the one
    /// set.
    fn mark_ready(&self, generation: u64) -> bool {
        self.write(|slot| {
            let current = slot.generation == generation && slot.conn.is_some();
            if current {
                slot.ready = true;
                slot.said_down = false;
            }
            current
        })
    }

    /// Says the connection of `generation` isn't answering, if it is still
    /// the one set. True for the first caller since it was set or last
    /// ready, who logs it: once an outage, whoever finds it.
    fn say_down(&self, generation: u64) -> bool {
        self.write(|slot| {
            if slot.generation != generation {
                return false;
            }
            slot.ready = false;
            !std::mem::replace(&mut slot.said_down, true)
        })
    }

    /// The connection, its generation and whether it is ready, if one is
    /// set.
    fn current(&self) -> Option<(Conn, u64, bool)> {
        self.read(|slot| {
            slot.conn
                .clone()
                .map(|conn| (conn, slot.generation, slot.ready))
        })
    }
}

/// `err`'s first line, with the password taken out: what the Settings form
/// and the log say. A request that didn't reach ClickHouse says why in its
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
