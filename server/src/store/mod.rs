//! The database: Meridian's records in Postgres, migrated when it opens.
//! Analytics live in ClickHouse, not here.
//!
//! The store keeps two pools. The read pool's transactions are read-only, so
//! a query that changes anything fails there. Every write goes through
//! [`Store::write`], a transaction that first takes one advisory lock: writers
//! run one at a time, so a read-then-write (the next free mesh index, a
//! deployment that must still be queued) sees no other writer between its
//! read and its write, whatever else runs beside it.
//!
//! The schema's conventions are in the header of
//! `server/migrations/0001_init.sql`.

use std::time::Duration;

use sqlx::postgres::{PgConnectOptions, PgPool, PgPoolOptions};
use sqlx::{Postgres, Transaction};
use time::OffsetDateTime;

/// The most read connections open at once.
const READERS: u32 = 8;
/// The most write connections open at once. Writers queue on the lock, so
/// more would only wait.
const WRITERS: u32 = 4;
/// How long opening waits for Postgres to answer: at boot it may start a
/// moment after Meridian.
const OPEN_WAIT: Duration = Duration::from_mins(2);
/// The advisory lock every write transaction holds: "meridian" in ASCII.
const WRITE_LOCK: i64 = 0x6d65_7269_6469_616e;
/// Postgres's bounds on a writer, so one that stalls can't hold the write
/// lock, and with it every other writer, for good: how long it may wait for
/// a lock, the write lock included, and how long it may sit idle in its
/// transaction. A writer past either fails, and its transaction rolls back.
const WRITER_LIMITS: [(&str, &str); 2] = [
    ("lock_timeout", "30s"),
    ("idle_in_transaction_session_timeout", "60s"),
];
/// How long a read may run: the pages' queries take milliseconds.
const READER_LIMITS: [(&str, &str); 2] = [
    ("default_transaction_read_only", "on"),
    ("statement_timeout", "30s"),
];
/// Postgres's code for a lock not taken in time.
pub const LOCK_NOT_AVAILABLE: &str = "55P03";

/// A write transaction: commit it, or drop it to roll back.
pub type Tx = Transaction<'static, Postgres>;

#[derive(Debug, thiserror::Error)]
pub enum StoreError {
    #[error("MERIDIAN_DATABASE_URL isn't a Postgres URL")]
    Url(#[source] sqlx::Error),
    #[error("connect to Postgres")]
    Open(#[source] sqlx::Error),
    #[error("migrate the database")]
    Migrate(#[source] sqlx::migrate::MigrateError),
}

/// The database. Cloning it is cheap: the clones share the connections.
#[derive(Clone, Debug)]
pub struct Store {
    read: PgPool,
    write: PgPool,
    /// Where it connects: `host:port`, or the socket's path.
    address: String,
}

/// What Postgres says about itself, for Settings → Database.
#[derive(Clone, Debug)]
pub struct About {
    /// Its version, such as `18.1`.
    pub version: String,
    pub database: String,
    pub user: String,
    /// The database's size on disk.
    pub bytes: i64,
}

impl Store {
    /// Connects to the database at `url`, waiting for it to come up, and
    /// brings its schema up to date.
    pub async fn open(url: &str) -> Result<Self, StoreError> {
        let options: PgConnectOptions = url.parse().map_err(StoreError::Url)?;
        let options = options.application_name("meridian");
        let address = options.get_socket().map_or_else(
            || format!("{}:{}", options.get_host(), options.get_port()),
            |socket| socket.display().to_string(),
        );

        let write = PgPoolOptions::new()
            .max_connections(WRITERS)
            // A burst of snapshots can hold every writer connection for a
            // while, so waiting for one gets a minute; waiting for the lock
            // once connected is bounded by `WRITER_LIMITS`.
            .acquire_timeout(Duration::from_mins(1))
            .connect_lazy_with(options.clone().options(WRITER_LIMITS));
        wait_for(&write).await?;
        sqlx::migrate!("./migrations")
            .run(&write)
            .await
            .map_err(StoreError::Migrate)?;

        let read = PgPoolOptions::new()
            .max_connections(READERS)
            .connect_lazy_with(options.options(READER_LIMITS));
        Ok(Self {
            read,
            write,
            address,
        })
    }

    /// The read pool. A query that changes anything fails here: writes go
    /// through [`Store::write`].
    pub fn read(&self) -> &PgPool {
        &self.read
    }

    /// Begins a write transaction, waiting for the writers ahead of it.
    /// Commit it with `tx.commit().await`; dropping it rolls back.
    pub async fn write(&self) -> Result<Tx, sqlx::Error> {
        let mut tx = self.write.begin().await?;
        sqlx::query("SELECT pg_advisory_xact_lock($1)")
            .bind(WRITE_LOCK)
            .execute(&mut *tx)
            .await?;
        Ok(tx)
    }

    /// Whether the database answers, for the health check.
    pub async fn ping(&self) -> Result<(), sqlx::Error> {
        sqlx::query("SELECT 1").execute(&self.read).await.map(drop)
    }

    /// Where the store connects: `host:port`, or the socket's path.
    pub fn address(&self) -> &str {
        &self.address
    }

    /// Asks Postgres its version, the database, the user and its size.
    pub async fn about(&self) -> Result<About, sqlx::Error> {
        let (version, database, user, bytes) = sqlx::query_as::<_, (String, String, String, i64)>(
            "SELECT current_setting('server_version'), current_database()::text,
                 current_user::text, pg_database_size(current_database())",
        )
        .fetch_one(&self.read)
        .await?;
        // Packagers add their own build after a space: "18.1 (Debian …)".
        let version = version
            .split_whitespace()
            .next()
            .unwrap_or_default()
            .to_owned();
        Ok(About {
            version,
            database,
            user,
            bytes,
        })
    }

    /// Closes every connection, waiting for the ones in use.
    pub async fn close(&self) {
        self.read.close().await;
        self.write.close().await;
    }
}

/// Waits until Postgres takes a connection, for up to [`OPEN_WAIT`].
async fn wait_for(pool: &PgPool) -> Result<(), StoreError> {
    let started = tokio::time::Instant::now();
    loop {
        match pool.acquire().await {
            Ok(_) => return Ok(()),
            Err(err) if started.elapsed() < OPEN_WAIT => {
                tracing::info!(error = %err, "waiting for Postgres");
                tokio::time::sleep(Duration::from_secs(2)).await;
            }
            Err(err) => return Err(StoreError::Open(err)),
        }
    }
}

/// The current time as the store keeps it: UTC, in whole seconds.
pub fn now() -> OffsetDateTime {
    let now = OffsetDateTime::now_utc();
    now.replace_nanosecond(0).unwrap_or(now)
}
