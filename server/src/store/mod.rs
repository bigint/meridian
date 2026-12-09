//! Every write goes through [`Store::write`] or [`Store::write_in`]. A global writer holds the advisory
//! lock alone, so global writers run one at a time and exclude every scoped one. A scoped writer shares
//! it and locks only its scope, so writers of different servers or builds run side by side.
//! [`Presence`]'s checkpoint and [`Store::forget_changes`] share it too, with no scope: neither writes
//! a row another writer does.

mod fold;
mod presence;

use std::time::Duration;

use sqlx::migrate::Migrator;
use sqlx::postgres::{PgConnectOptions, PgPool, PgPoolOptions};
use sqlx::{Postgres, Transaction};
use time::OffsetDateTime;
use uuid::Uuid;

pub use self::fold::FoldError;
pub use self::presence::{Presence, Seen};

static MIGRATOR: Migrator = sqlx::migrate!("./migrations");

// Snapshot runners check on readers before they write.
const READERS: u32 = 16;
// Scoped writers run side by side; global ones still queue on the lock.
const WRITERS: u32 = 16;
// Postgres may start a moment after Meridian at boot.
const OPEN_WAIT: Duration = Duration::from_mins(2);
// "meridian" in ASCII.
const WRITE_LOCK: i64 = 0x6d65_7269_6469_616e;
// Scope locks use the two-int4 key space, which never meets `WRITE_LOCK`'s.
const SERVER_LOCKS: i32 = 1;
const BUILD_LOCKS: i32 = 2;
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

/// What a scoped writer may change: only rows of that server, or of that build.
#[derive(Clone, Copy, Debug)]
pub enum Scope {
    Server(Uuid),
    Build(Uuid),
}

impl Scope {
    // Two ids folding to one key only wait on each other.
    fn key(self) -> (i32, i32) {
        let (class, id) = match self {
            Self::Server(id) => (SERVER_LOCKS, id),
            Self::Build(id) => (BUILD_LOCKS, id),
        };
        let (high, low) = id.as_u64_pair();
        let folded = high ^ low;
        // Each half fits in 32 bits, so neither conversion fails.
        let half = |bits: u64| u32::try_from(bits & u64::from(u32::MAX)).unwrap_or_default();
        let key = half(folded) ^ half(folded >> 32);
        (class, i32::from_le_bytes(key.to_le_bytes()))
    }
}

#[derive(Debug, thiserror::Error)]
pub enum StoreError {
    #[error("MERIDIAN_DATABASE_URL isn't a Postgres URL")]
    Url(#[source] sqlx::Error),
    #[error("connect to Postgres")]
    Open(#[source] sqlx::Error),
    #[error("fold the database's migrations")]
    Fold(#[source] FoldError),
    #[error("migrate the database")]
    Migrate(#[source] sqlx::migrate::MigrateError),
}

/// For the lead's connection only: a held turn waits on Cloudflare, idle far longer.
const LEAD_SETTINGS: [&str; 4] = [
    // Ended once idle this long: a holder that stopped checking has hung.
    "SET idle_session_timeout = '30s'",
    // A holder whose host went away without a word is found within about 25 s.
    "SET tcp_keepalives_idle = 10",
    "SET tcp_keepalives_interval = 5",
    "SET tcp_keepalives_count = 3",
];

/// An advisory lock on its own connection, outside the pool.
#[derive(Debug)]
pub struct Held {
    conn: sqlx::PgConnection,
}

impl Held {
    /// Fails once the connection, and so the lock, is gone.
    pub async fn check(&mut self) -> Result<(), sqlx::Error> {
        sqlx::query("SELECT 1")
            .execute(&mut self.conn)
            .await
            .map(drop)
    }

    pub async fn release(self) {
        use sqlx::Connection as _;
        let _ = self.conn.close().await;
    }
}

#[derive(Clone, Debug)]
pub struct Store {
    read: PgPool,
    write: PgPool,
    presence: Presence,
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
        fold::fold(&write, &MIGRATOR)
            .await
            .map_err(StoreError::Fold)?;
        MIGRATOR.run(&write).await.map_err(StoreError::Migrate)?;

        let read = PgPoolOptions::new()
            .max_connections(READERS)
            .connect_lazy_with(options.options(READER_LIMITS));
        Ok(Self {
            read,
            write,
            presence: Presence::default(),
        })
    }

    // Read-only: writes go through [`Store::write`].
    pub fn read(&self) -> &PgPool {
        &self.read
    }

    /// Held by one replica at a time until [`Held::release`]; a replica that dies lets go with its
    /// connection.
    pub async fn hold(&self, key: i64) -> Result<Held, sqlx::Error> {
        let mut conn = self.write.acquire().await?.detach();
        sqlx::query("SELECT pg_advisory_lock($1)")
            .bind(key)
            .execute(&mut conn)
            .await?;
        Ok(Held { conn })
    }

    /// Like [`Store::hold`], but `None` at once if another replica holds it. Postgres lets go of
    /// it soon after the holder stops checking it every few seconds, as [`Held::check`] does, or
    /// its host goes silent; otherwise a dead or hung holder would keep it for hours.
    pub async fn try_lead(&self, key: i64) -> Result<Option<Held>, sqlx::Error> {
        let mut conn = self.write.acquire().await?.detach();
        for setting in LEAD_SETTINGS {
            sqlx::query(setting).execute(&mut conn).await?;
        }
        let held = sqlx::query_scalar::<_, bool>("SELECT pg_try_advisory_lock($1)")
            .bind(key)
            .fetch_one(&mut conn)
            .await?;
        Ok(held.then_some(Held { conn }))
    }

    /// A hint to every replica; needs no lock, and the read pool is read only.
    pub async fn notify(&self, channel: &str, payload: &str) -> Result<(), sqlx::Error> {
        sqlx::query("SELECT pg_notify($1, $2)")
            .bind(channel)
            .bind(payload)
            .execute(&self.write)
            .await
            .map(drop)
    }

    /// For the replicas' own notes (who is here, which agent lines each holds): no lock, since
    /// nothing in the change feed reads them.
    pub fn notes(&self) -> &PgPool {
        &self.write
    }

    pub async fn write(&self) -> Result<Tx, sqlx::Error> {
        let mut tx = self.write.begin().await?;
        sqlx::query("SELECT pg_advisory_xact_lock($1)")
            .bind(WRITE_LOCK)
            .execute(&mut *tx)
            .await?;
        Ok(tx)
    }

    /// Always the global lock first, then the scope's, so two writers never wait on each other in a ring.
    pub async fn write_in(&self, scope: Scope) -> Result<Tx, sqlx::Error> {
        let mut tx = self.write.begin().await?;
        sqlx::query("SELECT pg_advisory_xact_lock_shared($1)")
            .bind(WRITE_LOCK)
            .execute(&mut *tx)
            .await?;
        let (class, key) = scope.key();
        sqlx::query("SELECT pg_advisory_xact_lock($1, $2)")
            .bind(class)
            .bind(key)
            .execute(&mut *tx)
            .await?;
        Ok(tx)
    }

    /// Changes every feed has had time to take: older than `before`, from finished transactions only,
    /// so a change an older transaction still holds back stays until it can be taken.
    pub async fn forget_changes(&self, before: OffsetDateTime) -> Result<(), sqlx::Error> {
        let mut tx = self.write.begin().await?;
        sqlx::query("SELECT pg_advisory_xact_lock_shared($1)")
            .bind(WRITE_LOCK)
            .execute(&mut *tx)
            .await?;
        sqlx::query(
            "DELETE FROM changes
             WHERE at < $1 AND xid < pg_snapshot_xmin(pg_current_snapshot())",
        )
        .bind(before)
        .execute(&mut *tx)
        .await?;
        tx.commit().await
    }

    /// Liveness heard since the last checkpoint, newer than Postgres's.
    pub fn presence(&self) -> &Presence {
        &self.presence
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
