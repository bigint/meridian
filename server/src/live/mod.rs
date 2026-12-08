//! Everything is in memory; a slow reader loses messages rather than holding anyone up.

mod agent;
pub(crate) mod frames;
mod pages;
mod registry;
pub(crate) mod socket;
mod traffic;
mod viewer;

use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;
use uuid::Uuid;

use axum::Router;
use axum::routing::get;
use meridian_proto::agent::line::ServerMessage;
use tokio::sync::watch;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;

use self::frames::{to_agent, to_page};
use self::registry::{ConnId, LEASE, Registry, whole_seconds};
use crate::api::AppState;
use crate::auth::grants::Grants;
use crate::store::Store;
use crate::tasks::Tasks;

/// `RENEW_EVERY` in `web/lib/live.ts` must match.
pub const RENEW_EVERY: Duration = Duration::from_secs(10);
/// A hidden tab's timers slow down.
pub const SILENCE: Duration = Duration::from_secs(75);
pub const REFRESH_EVERY: Duration = Duration::from_secs(2);
pub const MAX_PLACEMENTS: usize = 20;
fn placements_limit() -> i64 {
    i64::try_from(MAX_PLACEMENTS).unwrap_or(i64::MAX)
}
const SWEEP_EVERY: Duration = Duration::from_mins(1);

#[derive(Clone, Debug, PartialEq, Eq, sqlx::FromRow)]
pub struct Placement {
    pub id: Uuid,
    pub server_id: Uuid,
    pub container_id: String,
}

#[derive(Clone, Debug)]
pub struct Hub {
    inner: Arc<Inner>,
}

#[derive(Debug)]
struct Inner {
    store: Store,
    grants: Grants,
    changes: watch::Sender<u64>,
    refreshes: watch::Sender<u64>,
    /// A mutex, not a task: nothing awaits while holding it.
    registry: Mutex<Registry>,
    shutdown: CancellationToken,
    next_id: AtomicU64,
}

impl Hub {
    pub fn new(store: Store, grants: Grants) -> Self {
        Self {
            inner: Arc::new(Inner {
                store,
                grants,
                changes: watch::Sender::new(0),
                refreshes: watch::Sender::new(0),
                registry: Mutex::new(Registry::default()),
                shutdown: CancellationToken::new(),
                next_id: AtomicU64::new(1),
            }),
        }
    }

    pub fn store(&self) -> &Store {
        &self.inner.store
    }

    pub fn grants(&self) -> &Grants {
        &self.inner.grants
    }

    pub fn changed(&self) {
        self.inner.changes.send_modify(|n| *n = n.wrapping_add(1));
    }

    pub fn disconnect_token(&self, token_id: Uuid) {
        let lines: Vec<_> = self.registry().tokens.members(&token_id).cloned().collect();
        for outbox in lines {
            refuse(outbox);
        }
    }

    pub fn end_session(&self, session_id: Uuid) {
        self.close_readers(|session| session == session_id);
    }

    pub fn end_other_sessions(&self, keep_session_id: Uuid) {
        self.close_readers(|session| session != keep_session_id);
    }

    pub fn build_log(&self, deployment_id: Uuid, text: &str) {
        let registry = self.registry();
        if registry.builds.any(&deployment_id) {
            registry
                .builds
                .send(&deployment_id, &to_page("build", text));
        }
    }

    /// Hangs up every line at the end, since HTTP's drain doesn't close upgraded connections.
    pub async fn run(&self, cancel: CancellationToken) {
        let mut changes = self.inner.changes.subscribe();
        let mut refresh = tokio::time::interval(REFRESH_EVERY);
        refresh.set_missed_tick_behavior(MissedTickBehavior::Delay);
        let mut sweep = tokio::time::interval_at(Instant::now() + SWEEP_EVERY, SWEEP_EVERY);
        loop {
            tokio::select! {
                () = cancel.cancelled() => break,
                _ = refresh.tick() => {
                    if changes.has_changed().unwrap_or(false) {
                        changes.mark_unchanged();
                        self.inner.refreshes.send_modify(|n| *n = n.wrapping_add(1));
                    }
                }
                _ = sweep.tick() => self.registry().leases.sweep(Instant::now()),
            }
        }
        self.inner.shutdown.cancel();
    }

    fn watch(&self, server: Uuid) {
        let mut registry = self.registry();
        if registry.leases.watch(server, Instant::now()) {
            registry
                .agents
                .send(&server, &to_agent(&watch_message(LEASE)));
        }
    }

    fn tail(&self, placement: &Placement, backlog: u32) {
        let mut registry = self.registry();
        if registry.leases.tail(placement.id, backlog, Instant::now()) {
            let message = tail_message(&placement.container_id, LEASE, backlog);
            registry
                .agents
                .send(&placement.server_id, &to_agent(&message));
        }
    }

    fn watch_traffic(&self, subject: &str, proxies: &[Placement]) {
        self.registry().leases.watch_traffic(
            subject,
            proxies.iter().map(|p| p.server_id),
            Instant::now(),
        );
    }

    fn close_readers(&self, matches: impl Fn(Uuid) -> bool) {
        for reader in self.registry().readers.values() {
            if matches(reader.session) {
                reader.outbox.close();
            }
        }
    }

    fn registry(&self) -> MutexGuard<'_, Registry> {
        // A panic while holding the lock leaves well-formed maps; carrying on beats taking every live page down.
        self.inner
            .registry
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
    }

    fn next_id(&self) -> ConnId {
        self.inner.next_id.fetch_add(1, Ordering::Relaxed)
    }

    fn shutdown(&self) -> &CancellationToken {
        &self.inner.shutdown
    }

    fn refreshes(&self) -> watch::Receiver<u64> {
        self.inner.refreshes.subscribe()
    }
}

fn refuse(outbox: registry::Outbox) {
    outbox.send(to_agent(&ServerMessage::Refused));
    tokio::spawn(async move {
        tokio::time::sleep(Duration::from_millis(200)).await;
        outbox.close();
    });
}

fn watch_message(left: Duration) -> ServerMessage {
    ServerMessage::Watch {
        seconds: whole_seconds(left),
    }
}

fn tail_message(container: &str, left: Duration, backlog: u32) -> ServerMessage {
    ServerMessage::Tail {
        container: container.to_owned(),
        seconds: whole_seconds(left),
        backlog,
    }
}

pub fn routes() -> Router<AppState> {
    Router::new()
        .route(meridian_proto::agent::line::LINE_PATH, get(agent::serve))
        .route("/live", get(viewer::serve))
}

pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("live");
    let hub = state.live.clone();
    let cancel = group.token();
    group.spawn(async move { hub.run(cancel).await });
}
