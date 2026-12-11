use std::time::Duration;

use meridian_proto::runtime::report;
use tokio_util::sync::CancellationToken;

use super::{ClickHouseError, Client, Params, first_line, run, scrub, set, timed};
use crate::api::AppState;
use crate::history;
use crate::store::Store;
use crate::tasks::Tasks;

const RETRY_EVERY: Duration = Duration::from_secs(10);
const PING_EVERY: Duration = Duration::from_secs(30);

#[derive(Debug, thiserror::Error)]
enum PrepareError {
    #[error("make the database")]
    Database(#[source] ClickHouseError),
    #[error("make the tables")]
    Tables(#[source] ClickHouseError),
}

pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("clickhouse");
    let cancel = group.token();
    let state = state.clone();
    group.spawn(async move { state.clickhouse.keep(&state.store, cancel).await });
}

impl Client {
    /// After an outage the tables are made again, since they may be lost.
    pub async fn keep(&self, store: &Store, cancel: CancellationToken) {
        let conn = self.conn();
        let mut wait = Duration::ZERO;
        let mut said_unprepared = false;
        loop {
            tokio::select! {
                () = cancel.cancelled() => return,
                () = self.inner.kick.notified() => {}
                () = tokio::time::sleep(wait) => {}
            }
            wait = RETRY_EVERY;
            let Some(pinged) = cancel.run_until_cancelled(self.ping()).await else {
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
                let Some(prepared) = cancel.run_until_cancelled(self.prepare()).await else {
                    return;
                };
                if let Err(err) = prepared {
                    if !std::mem::replace(&mut said_unprepared, true) {
                        let error = scrub(&report(&err), &conn.password);
                        tracing::warn!(error, "ClickHouse: prepare history");
                    }
                    continue;
                }
                self.mark_ready();
                said_unprepared = false;
                tracing::info!(database = conn.database, "ClickHouse is ready");
                // Tables made anew have the schema's default TTL.
                if cancel
                    .run_until_cancelled(self.apply_saved_retention(store))
                    .await
                    .is_none()
                {
                    return;
                }
            }
            wait = PING_EVERY;
        }
    }

    /// Reads the saved retention and applies it; one at a time, so the newest save wins.
    pub async fn apply_saved_retention(&self, store: &Store) {
        let _held = self.inner.retention.lock().await;
        let applied = match history::retention(store).await {
            Ok(retention) => match self.active() {
                Ok(()) => self.note(self.retain(retention).await),
                Err(err) => Err(err),
            },
            Err(err) => {
                tracing::warn!(error = report(&err), "read the saved retention");
                return;
            }
        };
        if let Err(err) = applied {
            let error = scrub(&report(&err), &self.conn().password);
            tracing::warn!(error, "ClickHouse: apply the saved retention");
        }
    }

    /// Names no database: it may not exist yet.
    async fn ping(&self) -> Result<(), ClickHouseError> {
        timed(self.inner.bare.query("SELECT 1").execute()).await
    }

    async fn prepare(&self) -> Result<(), PrepareError> {
        let mut db = Params::new();
        set(&mut db, "db", self.conn().database.as_str());
        run(
            &self.inner.bare,
            "CREATE DATABASE IF NOT EXISTS {db:Identifier}",
            &db,
        )
        .await
        .map_err(PrepareError::Database)?;
        self.make_tables().await.map_err(PrepareError::Tables)
    }
}
