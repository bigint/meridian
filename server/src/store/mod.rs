//! Every write goes through [`Store::write`], which takes one advisory lock so writers run one at a time.

use std::time::Duration;

use sqlx::postgres::{PgConnectOptions, PgPool, PgPoolOptions};
use sqlx::{Postgres, Transaction};
use time::OffsetDateTime;

const READERS: u32 = 8;
// Writers queue on the lock, so more would only wait.
const WRITERS: u32 = 4;
// Postgres may start a moment after Meridian at boot.
const OPEN_WAIT: Duration = Duration::from_mins(2);
// "meridian" in ASCII.
const WRITE_LOCK: i64 = 0x6d65_7269_6469_616e;
// So a stalled writer can't hold the write lock, and every other writer, for good.
const WRITER_LIMITS: [(&str, &str); 2] = [
    ("lock_timeout", "30s"),
    ("idle_in_transaction_session_timeout", "60s"),
];
const READER_LIMITS: [(&str, &str); 2] = [
    ("default_transaction_read_only", "on"),
    ("statement_timeout", "30s"),
];
// Postgres's lock_not_available.
pub const LOCK_NOT_AVAILABLE: &str = "55P03";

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

#[derive(Clone, Debug)]
pub struct Store {
    read: PgPool,
    write: PgPool,
}

#[derive(Clone, Debug)]
pub struct About {
    pub version: String,
    pub bytes: i64,
}

impl Store {
    pub async fn open(url: &str) -> Result<Self, StoreError> {
        let options: PgConnectOptions = url.parse().map_err(StoreError::Url)?;
        let options = options.application_name("meridian");

        let write = PgPoolOptions::new()
            .max_connections(WRITERS)
            // A burst of snapshots can hold every writer for a while; the lock wait is bounded by `WRITER_LIMITS`.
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
        Ok(Self { read, write })
    }

    // Read-only: writes go through [`Store::write`].
    pub fn read(&self) -> &PgPool {
        &self.read
    }

    pub async fn write(&self) -> Result<Tx, sqlx::Error> {
        let mut tx = self.write.begin().await?;
        sqlx::query("SELECT pg_advisory_xact_lock($1)")
            .bind(WRITE_LOCK)
            .execute(&mut *tx)
            .await?;
        Ok(tx)
    }

    pub async fn ping(&self) -> Result<(), sqlx::Error> {
        sqlx::query("SELECT 1").execute(&self.read).await.map(drop)
    }

    pub async fn about(&self) -> Result<About, sqlx::Error> {
        let (version, bytes) = sqlx::query_as::<_, (String, i64)>(
            "SELECT current_setting('server_version'), pg_database_size(current_database())",
        )
        .fetch_one(&self.read)
        .await?;
        // Packagers add their own build after a space: "18.1 (Debian …)".
        let version = version
            .split_whitespace()
            .next()
            .unwrap_or_default()
            .to_owned();
        Ok(About { version, bytes })
    }

    pub async fn close(&self) {
        self.read.close().await;
        self.write.close().await;
    }
}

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

pub fn now() -> OffsetDateTime {
    let now = OffsetDateTime::now_utc();
    now.replace_nanosecond(0).unwrap_or(now)
}
