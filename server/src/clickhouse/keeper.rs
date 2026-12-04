//! Keeping the connection ready in the background. The ClickHouse is the
//! one `MERIDIAN_CLICKHOUSE_*` names (the installer and `bin/dev` run it
//! beside Meridian), tried until it answers; until then, and while it
//! doesn't answer, history is unavailable.

use std::time::Duration;

use serde::Deserialize;
use tokio_util::sync::CancellationToken;

use super::{ClickHouseError, Client, Conn, Params, first_line, scrub, set};
use crate::api::AppState;
use crate::history;
use crate::report::report;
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
    #[error("read retention")]
    Retention(#[source] sqlx::Error),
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
    /// Keeps the connection ready until `cancel`: it pings, makes the
    /// database and tables and applies retention, trying every 10 s until
    /// that works, then pings every 30 s. When ClickHouse went down, coming
    /// back needs the database and migrations checked, which remakes them if
    /// they were lost; retention is applied again only then, so a blip
    /// doesn't wait on Postgres or rewrite every table's TTL.
    pub async fn keep(&self, store: &Store, cancel: CancellationToken) {
        let conn = self.conn();
        let mut wait = Duration::ZERO;
        // Whether a failed preparing was logged since it was last ready.
        let mut said_unprepared = false;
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
                let Some(prepared) = cancel
                    .run_until_cancelled(self.prepare(conn, store, again))
                    .await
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
            wait = PING_EVERY;
        }
    }

    /// Whether ClickHouse answers, naming no database: it may not be made
    /// yet.
    async fn ping(&self, conn: &Conn) -> Result<(), ClickHouseError> {
        #[derive(Deserialize)]
        struct One {
            #[allow(dead_code, reason = "decoded to check the answer's shape")]
            one: u8,
        }
        self.read_rows::<One>(&bare(conn), "SELECT 1 AS one", &Params::new())
            .await
            .map(drop)
    }

    /// Makes the database and its tables, and applies the retention the
    /// settings keep: `again` once this process prepared it before, when
    /// retention is applied only to tables just made.
    async fn prepare(&self, conn: &Conn, store: &Store, again: bool) -> Result<(), PrepareError> {
        self.make_database(conn)
            .await
            .map_err(PrepareError::Database)?;
        let migrated = self.migrate(conn).await.map_err(PrepareError::Migrate)?;
        if again && !migrated {
            return Ok(());
        }
        let retention = history::retention(store)
            .await
            .map_err(PrepareError::Retention)?;
        self.retain(conn, retention)
            .await
            .map_err(PrepareError::Apply)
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
