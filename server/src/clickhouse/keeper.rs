//! Keeping the connection ready in the background. A saved connection is
//! used at start and retried until it answers; with none saved, the seed
//! from `MERIDIAN_CLICKHOUSE_*` (the ClickHouse the installer or `bin/dev`
//! runs) is connected and saved, as if submitted in Settings. Meridian serves without either: history is then off, or
//! unavailable until ClickHouse answers.

use std::time::Duration;

use tokio_util::sync::CancellationToken;

use super::{ClickHouseError, Client, Conn, Params, first_line, scrub};
use crate::api::AppState;
use crate::history;
use crate::observability;
use crate::report::report;
use crate::store::{self, Store};
use crate::tasks::Tasks;

/// How often a connection that isn't ready is tried.
const RETRY_EVERY: Duration = Duration::from_secs(10);
/// How often a ready connection is pinged.
const PING_EVERY: Duration = Duration::from_secs(30);
/// How often, and how many more times, the seed is tried: the installer and
/// `bin/dev` start ClickHouse just before Meridian, so it may take a while to
/// accept.
const SEED_EVERY: Duration = Duration::from_secs(5);
const SEED_RETRIES: u32 = 12;

/// Why a connection that answers couldn't be made ready.
#[derive(Debug, thiserror::Error)]
enum PrepareError {
    #[error("migrate")]
    Migrate(#[source] ClickHouseError),
    #[error("read retention")]
    Retention(#[source] sqlx::Error),
    #[error("apply retention")]
    Apply(#[source] ClickHouseError),
}

/// Loads the saved connection, connects the seed when nothing is saved,
/// and keeps the connection ready, in the "clickhouse" group.
pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("clickhouse");
    let cancel = group.token();
    let state = state.clone();
    group.spawn(async move {
        let client = &state.clickhouse;
        let saved = match observability::load(&state.store, state.vault.as_ref()).await {
            Ok(saved) => saved,
            Err(err) => {
                tracing::warn!(
                    error = report(&err),
                    "read the saved ClickHouse connection; history is off"
                );
                // Not the seed either: it would replace what is saved.
                client.keep(&state.store, cancel).await;
                return;
            }
        };
        let seed = state.config.clickhouse.clone();
        match saved {
            Some(conn) => {
                client.use_conn(conn);
                client.keep(&state.store, cancel).await;
            }
            None if !seed.url.is_empty() => {
                let conn = Conn {
                    url: seed.url,
                    user: seed.user,
                    password: seed.password,
                    database: if seed.database.is_empty() {
                        "meridian".to_owned()
                    } else {
                        seed.database
                    },
                };
                tokio::join!(
                    client.keep(&state.store, cancel.clone()),
                    connect_seed(&state, conn, cancel.clone()),
                );
            }
            None => client.keep(&state.store, cancel).await,
        }
    });
}

/// Why the seed couldn't be connected and saved.
#[derive(Debug, thiserror::Error)]
enum SeedError {
    #[error("read retention")]
    Retention(#[source] sqlx::Error),
    #[error(transparent)]
    Connect(super::ConnectError),
    #[error("save it")]
    Store(#[source] sqlx::Error),
    #[error("save it")]
    Save(#[source] observability::ObservabilityError),
}

/// Connects and saves the seed, trying for about a minute and logging
/// only the last failure.
async fn connect_seed(state: &AppState, conn: Conn, cancel: CancellationToken) {
    let mut attempt = 0;
    let failure = loop {
        let tried = async {
            let retention = history::retention(&state.store)
                .await
                .map_err(SeedError::Retention)?;
            state
                .clickhouse
                .connect(conn.clone(), retention)
                .await
                .map_err(SeedError::Connect)
        };
        match cancel.run_until_cancelled(tried).await {
            None => return,
            Some(Ok(_)) => break save_seed(state, &conn).await.err(),
            Some(Err(err)) if attempt >= SEED_RETRIES => break Some(err),
            Some(Err(_)) => {}
        }
        attempt += 1;
        if cancel
            .run_until_cancelled(tokio::time::sleep(SEED_EVERY))
            .await
            .is_none()
        {
            return;
        }
    };
    if let Some(err) = failure {
        tracing::warn!(
            error = report(&err),
            "connect the ClickHouse given in the environment"
        );
    }
}

/// Saves the seed as Settings would, so the next start uses it.
async fn save_seed(state: &AppState, conn: &Conn) -> Result<(), SeedError> {
    let vault = state
        .vault
        .as_ref()
        .ok_or(SeedError::Save(observability::ObservabilityError::NoVault))?;
    let mut tx = state.store.write().await.map_err(SeedError::Store)?;
    observability::save(&mut tx, vault, conn, store::now())
        .await
        .map_err(SeedError::Save)?;
    tx.commit().await.map_err(SeedError::Store)
}

impl Client {
    /// Keeps the connection ready until `cancel`: while one is set it pings,
    /// makes the tables and applies retention, trying every 10 s until that
    /// works, then pings every 30 s. A connection that went down is migrated
    /// again when it comes back.
    pub async fn keep(&self, store: &Store, cancel: CancellationToken) {
        let mut wait = Duration::ZERO;
        // The generation whose failed preparing was last logged.
        let mut unprepared = 0;
        loop {
            tokio::select! {
                () = cancel.cancelled() => return,
                () = self.inner.kick.notified() => {}
                () = tokio::time::sleep(wait) => {}
            }
            wait = RETRY_EVERY;
            let Some((conn, generation, ready)) = self.current() else {
                continue;
            };
            let Some(pinged) = cancel.run_until_cancelled(self.ping(&conn)).await else {
                return;
            };
            if let Err(err) = pinged {
                if self.say_down(generation) {
                    tracing::warn!(
                        error = first_line(&err, &conn.password),
                        "ClickHouse isn't answering; history is unavailable"
                    );
                }
                continue;
            }
            if !ready {
                let Some(prepared) = cancel.run_until_cancelled(self.prepare(&conn, store)).await
                else {
                    return;
                };
                if let Err(err) = prepared {
                    if unprepared != generation {
                        let error = scrub(&report(&err), &conn.password);
                        tracing::warn!(error, "ClickHouse: prepare history");
                        unprepared = generation;
                    }
                    continue;
                }
                if !self.mark_ready(generation) {
                    // Changed meanwhile: go around for the new one.
                    continue;
                }
                tracing::info!(database = conn.database, "ClickHouse is ready");
            }
            wait = PING_EVERY;
        }
    }

    async fn ping(&self, conn: &Conn) -> Result<(), ClickHouseError> {
        #[derive(serde::Deserialize)]
        struct One {
            #[allow(dead_code, reason = "decoded to check the answer's shape")]
            one: u8,
        }
        self.read_rows::<One>(conn, "SELECT 1 AS one", &Params::new())
            .await
            .map(drop)
    }

    /// Makes the tables and applies the retention the settings keep.
    async fn prepare(&self, conn: &Conn, store: &Store) -> Result<(), PrepareError> {
        self.migrate(conn).await.map_err(PrepareError::Migrate)?;
        let retention = history::retention(store)
            .await
            .map_err(PrepareError::Retention)?;
        self.retain(conn, retention)
            .await
            .map_err(PrepareError::Apply)
    }
}
