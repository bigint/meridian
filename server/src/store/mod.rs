//! The database: one SQLite file in the data directory, migrated when it
//! opens.
//!
//! SQLite takes one writer at a time, so the store keeps one connection for
//! writes and a pool of read-only connections beside it. In WAL mode readers
//! never wait for the writer, and the writer never waits for readers. Every
//! write goes through [`Store::write`], a transaction begun `IMMEDIATE` on the
//! one write connection: writers queue for that connection instead of racing
//! for the file lock and failing with `SQLITE_BUSY` halfway through.
//!
//! The schema's conventions (times as Unix seconds, JSON as checked text) are
//! in the header of `server/migrations/0001_init.sql`.

use std::path::{Path, PathBuf};
use std::time::Duration;

use sqlx::sqlite::{
    SqliteConnectOptions, SqliteJournalMode, SqlitePool, SqlitePoolOptions, SqliteSynchronous,
};
use sqlx::{Sqlite, Transaction};
use time::OffsetDateTime;

/// How long a statement waits on a lock another process holds (a backup, or
/// `meridian join-token` beside the server) before it fails.
const BUSY_TIMEOUT: Duration = Duration::from_secs(5);
/// The most read connections open at once.
const READERS: u32 = 8;

/// A write transaction: commit it, or drop it to roll back.
pub type Tx = Transaction<'static, Sqlite>;

#[derive(Debug, thiserror::Error)]
pub enum StoreError {
    #[error("open the database {}", path.display())]
    Open {
        path: PathBuf,
        #[source]
        source: sqlx::Error,
    },
    #[error("migrate the database")]
    Migrate(#[source] sqlx::migrate::MigrateError),
}

/// The database. Cloning it is cheap: the clones share the connections.
#[derive(Clone, Debug)]
pub struct Store {
    read: SqlitePool,
    write: SqlitePool,
}

impl Store {
    /// Opens the database at `path`, creating it if it is missing, and
    /// brings its schema up to date.
    pub async fn open(path: &Path) -> Result<Self, StoreError> {
        let open_err = |source| StoreError::Open {
            path: path.to_owned(),
            source,
        };
        let options = SqliteConnectOptions::new()
            .filename(path)
            .journal_mode(SqliteJournalMode::Wal)
            .synchronous(SqliteSynchronous::Normal)
            .foreign_keys(true)
            .busy_timeout(BUSY_TIMEOUT);

        let write = SqlitePoolOptions::new()
            .max_connections(1)
            .min_connections(1)
            // A writer queues behind the others for the one connection; a
            // burst of snapshots may make that wait long, so it isn't cut
            // short.
            .acquire_timeout(Duration::from_mins(1))
            .connect_with(options.clone().create_if_missing(true))
            .await
            .map_err(open_err)?;
        sqlx::migrate!("./migrations")
            .run(&write)
            .await
            .map_err(StoreError::Migrate)?;

        let read = SqlitePoolOptions::new()
            .max_connections(READERS)
            .connect_with(options.pragma("query_only", "ON"))
            .await
            .map_err(open_err)?;
        Ok(Self { read, write })
    }

    /// The read pool. A query that changes anything fails here: writes go
    /// through [`Store::write`].
    pub fn read(&self) -> &SqlitePool {
        &self.read
    }

    /// Begins a write transaction, waiting for the writers ahead of it.
    /// Commit it with `tx.commit().await`; dropping it rolls back.
    pub async fn write(&self) -> Result<Tx, sqlx::Error> {
        self.write.begin_with("BEGIN IMMEDIATE").await
    }

    /// Whether the database answers, for the health check.
    pub async fn ping(&self) -> Result<(), sqlx::Error> {
        sqlx::query("SELECT 1").execute(&self.read).await.map(drop)
    }

    /// Closes every connection, waiting for the ones in use.
    pub async fn close(&self) {
        self.read.close().await;
        self.write.close().await;
    }
}

/// The current time as the store keeps it: UTC, in whole seconds. Bind it as
/// `now.unix_timestamp()`.
pub fn now() -> OffsetDateTime {
    let now = OffsetDateTime::now_utc();
    now.replace_nanosecond(0).unwrap_or(now)
}
