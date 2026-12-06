//! Keeping the connection ready in the background. The ClickHouse is the
//! one `MERIDIAN_CLICKHOUSE_*` names (the installer and `bin/dev` run it
//! beside Meridian), tried until it answers; until then, and while it
//! doesn't answer, history is unavailable.

use std::time::Duration;

use meridian_proto::runtime::report;
use serde::Deserialize;
use serde::de::IgnoredAny;
use tokio_util::sync::CancellationToken;

use super::{ClickHouseError, Client, Conn, Params, first_line, scrub, set};
use crate::api::AppState;
use crate::history;
use crate::store::Store;
use crate::tasks::Tasks;

/// How often a connection that isn't ready is tried.
const RETRY_EVERY: Duration = Duration::from_secs(10);
/// How often a ready connection is pinged.
const PING_EVERY: Duration = Duration::from_secs(30);

/// Why a connection that answers couldn't be made ready.
#[derive(Debug, thiserror::Error)]
enum PrepareError {
    #[error("make the database")]
    Database(#[source] ClickHouseError),
    #[error("migrate")]
    Migrate(#[source] ClickHouseError),
}

/// Why the settings' retention couldn't be applied.
#[derive(Debug, thiserror::Error)]
enum RetainError {
    #[error("read retention")]
    Read(#[source] sqlx::Error),
    #[error("apply retention")]
    Apply(#[source] ClickHouseError),
}

/// Keeps ClickHouse ready, in the "clickhouse" group.
pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("clickhouse");
    let cancel = group.token();
    let state = state.clone();
    group.spawn(async move { state.clickhouse.keep(&state.store, cancel).await });
}

impl Client {
    /// Keeps the connection ready until `cancel`: it pings and makes the
    /// database and tables, trying every 10 s until that works, then pings
    /// every 30 s. When ClickHouse went down, coming back needs the database
    /// and migrations checked, which remakes them if they were lost. Once
    /// ready it applies the settings' retention when that is pending: after
    /// tables were made or migrated, or a change saved while ClickHouse was
    /// unavailable. So a blip doesn't wait on Postgres or rewrite every
    /// table's TTL, and retention, which only frees space, never keeps
    /// history unavailable.
    pub async fn keep(&self, store: &Store, cancel: CancellationToken) {
        let conn = self.conn();
        let mut wait = Duration::ZERO;
        // Whether a failed preparing was logged since it was last ready.
        let mut said_unprepared = false;
        // Whether a failed applying of the saved retention was logged since
        // one last worked: a read of the settings fails at every ping while
        // Postgres is down.
        let mut said_unapplied = false;
        loop {
            tokio::select! {
                () = cancel.cancelled() => return,
                () = self.inner.kick.notified() => {}
                () = tokio::time::sleep(wait) => {}
            }
            wait = RETRY_EVERY;
            let Some(pinged) = cancel.run_until_cancelled(self.ping(conn)).await else {
                return;
            };
            if let Err(err) = pinged {
                if self.say_down() {
                    tracing::warn!(
                        error = first_line(&err, &conn.password),
                        "ClickHouse isn't answering; history is unavailable"
                    );
                }
                continue;
            }
            if !self.ready() {
                let again = self.health(|health| health.prepared);
                let Some(prepared) = cancel.run_until_cancelled(self.prepare(conn, again)).await
                else {
                    return;
                };
                if let Err(err) = prepared {
                    if !std::mem::replace(&mut said_unprepared, true) {
                        let error = scrub(&report(&err), &conn.password);
                        tracing::warn!(error, "ClickHouse: prepare history");
                    }
                    continue;
                }
                self.health(|health| health.prepared = true);
                self.mark_ready();
                said_unprepared = false;
                tracing::info!(database = conn.database, "ClickHouse is ready");
            }
            let Some(applied) = cancel.run_until_cancelled(self.apply_pending(store)).await else {
                return;
            };
            match applied {
                Ok(()) => said_unapplied = false,
                // Going down was logged by whoever found it, and it stays
                // pending until ClickHouse is back.
                Err(RetainError::Apply(err)) if err.is_unavailable() => {}
                Err(err) => {
                    if !std::mem::replace(&mut said_unapplied, true) {
                        let error = scrub(&report(&err), &conn.password);
                        tracing::warn!(error, "ClickHouse: apply the saved retention");
                    }
                }
            }
            wait = PING_EVERY;
        }
    }

    /// Applies the retention the settings keep, if it is pending. A failed
    /// read of the settings leaves it pending, tried again at the next
    /// ping.
    async fn apply_pending(&self, store: &Store) -> Result<(), RetainError> {
        let mut pending = self.inner.retention_pending.lock().await;
        if !*pending {
            return Ok(());
        }
        let retention = history::retention(store).await.map_err(RetainError::Read)?;
        self.retain_now(&mut pending, retention)
            .await
            .map_err(RetainError::Apply)
    }

    /// Whether ClickHouse answers, naming no database: it may not be made
    /// yet.
    async fn ping(&self, conn: &Conn) -> Result<(), ClickHouseError> {
        self.read_rows::<IgnoredAny>(&bare(conn), "SELECT 1 AS one", &Params::new())
            .await
            .map(drop)
    }

    /// Makes the database and its tables, and leaves the retention the
    /// settings keep pending for them: `again` once this process prepared
    /// it before, when that is only for tables just made.
    async fn prepare(&self, conn: &Conn, again: bool) -> Result<(), PrepareError> {
        self.make_database(conn)
            .await
            .map_err(PrepareError::Database)?;
        let migrated = self.migrate(conn).await.map_err(PrepareError::Migrate)?;
        if !again || migrated {
            *self.inner.retention_pending.lock().await = true;
        }
        Ok(())
    }

    /// Makes `conn`'s database when it isn't there. A login that can't make
    /// one is fine when it is.
    async fn make_database(&self, conn: &Conn) -> Result<(), ClickHouseError> {
        #[derive(Deserialize)]
        struct Count {
            n: u64,
        }
        let bare = bare(conn);
        let mut db = Params::new();
        set(&mut db, "db", conn.database.as_str());
        let Err(err) = self
            .run(&bare, "CREATE DATABASE IF NOT EXISTS {db:Identifier}", &db)
            .await
        else {
            return Ok(());
        };
        let there = self
            .read_rows::<Count>(
                &bare,
                "SELECT count() AS n FROM system.databases WHERE name = {db:String}",
                &db,
            )
            .await
            .is_ok_and(|rows| rows.first().is_some_and(|c| c.n > 0));
        if there { Ok(()) } else { Err(err) }
    }
}

/// `conn` naming no database, for the requests made before it is known to
/// exist.
fn bare(conn: &Conn) -> Conn {
    Conn {
        database: String::new(),
        ..conn.clone()
    }
}
