//! Everything is in memory; a slow reader loses messages rather than holding anyone up.

mod agent;
pub(crate) mod frames;
mod pages;
mod peers;
mod registry;
mod signals;
pub(crate) mod socket;
mod topics;
mod traffic;
mod viewer;

use std::collections::{BTreeSet, HashMap};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;
use uuid::Uuid;

use axum::Router;
use axum::routing::get;
use meridian_proto::node::control::ToNode;
use meridian_proto::runtime::report;
use tokio::sync::{Notify, mpsc};
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;

use self::frames::{to_agent, to_page};
use self::peers::Ask;
use self::registry::{ConnId, LEASE, Registry, whole_seconds};
use self::signals::Signal;
use crate::api::AppState;
use crate::auth::grants::Grants;
use crate::store::Store;
use crate::tasks::Tasks;

pub(crate) use self::agent::AgentLine;
pub use self::peers::Replica;
pub use self::topics::Topic;

/// `RENEW_EVERY` in `web/lib/live.ts` must match.
pub const RENEW_EVERY: Duration = Duration::from_secs(10);
/// How long a page may stay open after its session ends, should the signal saying so be lost.
const SESSIONS_EVERY: Duration = Duration::from_secs(60);
/// A hidden tab's timers slow down.
pub const SILENCE: Duration = Duration::from_secs(75);
/// After the first topic moves, so the rest of a burst goes in the same signal.
const GATHER: Duration = Duration::from_millis(50);
/// Between signals, so a busy fleet sends a few a second, not one per move.
const MIN_GAP: Duration = Duration::from_millis(500);
/// Placements one page reads; its grant holds no more.
const MAX_PLACEMENTS: i64 = 20;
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
    replica: Replica,
    /// Wakes the Cloudflare pass, if this replica leads.
    kick: Arc<Notify>,
    /// A kick asked for since the last signal.
    kicked: AtomicBool,
    /// Rung when a topic moves or a kick is asked for.
    wake: Notify,
    said: mpsc::UnboundedSender<String>,
    asks: mpsc::UnboundedSender<Ask>,
    /// Taken once, by the tasks that drain them.
    queues: Mutex<Option<Queues>>,
    /// Topics that moved since the last signal: for every replica, and for this one's alone.
    pending: Mutex<BTreeSet<Topic>>,
    local: Mutex<BTreeSet<Topic>>,
    /// A mutex, not a task: nothing awaits while holding it.
    registry: Mutex<Registry>,
    shutdown: CancellationToken,
    next_id: AtomicU64,
}

#[derive(Debug)]
struct Queues {
    said: mpsc::UnboundedReceiver<String>,
    asks: mpsc::UnboundedReceiver<Ask>,
}

impl Hub {
    pub fn new(store: Store, grants: Grants, replica: Replica, kick: Arc<Notify>) -> Self {
        let (said, said_rx) = mpsc::unbounded_channel();
        let (asks, asks_rx) = mpsc::unbounded_channel();
        Self {
            inner: Arc::new(Inner {
                store,
                grants,
                replica,
                kick,
                kicked: AtomicBool::new(false),
                wake: Notify::new(),
                said,
                asks,
                queues: Mutex::new(Some(Queues {
                    said: said_rx,
                    asks: asks_rx,
                })),
                pending: Mutex::new(BTreeSet::new()),
                local: Mutex::new(BTreeSet::new()),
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

    pub fn replica(&self) -> Uuid {
        self.inner.replica.id
    }

    /// What this replica shows another to be one.
    pub fn peer_bearer(&self) -> String {
        format!("Bearer {}", self.inner.replica.key)
    }

    /// Whether the request comes from another replica.
    pub fn is_peer(&self, headers: &axum::http::HeaderMap) -> bool {
        peers::is_peer(&self.inner.replica, headers)
    }

    /// The leader's Cloudflare pass runs, within [`MIN_GAP`].
    pub fn kick_cloudflare(&self) {
        self.inner.kicked.store(true, Ordering::Relaxed);
        self.inner.wake.notify_one();
    }

    /// Tells every replica's browsers, within [`MIN_GAP`].
    pub fn publish(&self, topics: impl IntoIterator<Item = Topic>) {
        self.inner
            .pending
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .extend(topics);
        self.inner.wake.notify_one();
    }

    /// Tells this replica's browsers within [`MIN_GAP`]: the feed's changes, which every replica
    /// takes itself.
    pub fn publish_here(&self, topics: impl IntoIterator<Item = Topic>) {
        self.inner
            .local
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .extend(topics);
        self.inner.wake.notify_one();
    }

    /// What moved since the last signal, to every replica and to this one's pages.
    fn signal(&self) {
        let topics = std::mem::take(
            &mut *self
                .inner
                .pending
                .lock()
                .unwrap_or_else(PoisonError::into_inner),
        );
        self.say_topics(topics);
        if self.inner.kicked.swap(false, Ordering::Relaxed) {
            self.say(&Signal::Kick);
        }
        let here = std::mem::take(
            &mut *self
                .inner
                .local
                .lock()
                .unwrap_or_else(PoisonError::into_inner),
        );
        self.fan_out(here);
    }

    fn fan_out(&self, topics: impl IntoIterator<Item = Topic>) {
        let registry = self.registry();
        let mut lines: HashMap<ConnId, &registry::Outbox> = HashMap::new();
        for topic in topics {
            lines.extend(
                registry
                    .topics
                    .lines(&topic)
                    .map(|(id, outbox)| (*id, outbox)),
            );
        }
        refresh(lines.into_values());
    }

    /// Every page this replica serves, for when what moved isn't known.
    pub fn everyone(&self) {
        let registry = self.registry();
        let lines: HashMap<ConnId, &registry::Outbox> = registry
            .topics
            .all()
            .map(|(id, outbox)| (*id, outbox))
            .collect();
        refresh(lines.into_values());
    }

    /// On every replica: the token's line may be on any.
    pub fn disconnect_token(&self, token_id: Uuid) {
        self.refuse_token(token_id);
        self.say(&Signal::Token {
            from: self.replica(),
            token: token_id,
        });
    }

    pub fn end_session(&self, session_id: Uuid) {
        self.close_readers(|session| session == session_id);
        self.say(&Signal::EndSession {
            from: self.replica(),
            session: session_id,
        });
    }

    pub fn end_other_sessions(&self, keep_session_id: Uuid) {
        self.close_readers(|session| session != keep_session_id);
        self.say(&Signal::EndOtherSessions {
            from: self.replica(),
            keep: keep_session_id,
        });
    }

    /// The build's readers may be on any replica.
    pub fn build_log(&self, deployment_id: Uuid, text: &str) {
        self.build_log_here(deployment_id, text);
        self.say_build(deployment_id, text);
    }

    fn refuse_token(&self, token_id: Uuid) {
        let lines: Vec<_> = self.registry().tokens.members(&token_id).cloned().collect();
        for outbox in lines {
            refuse(&outbox);
        }
    }

    fn build_log_here(&self, deployment_id: Uuid, text: &str) {
        let registry = self.registry();
        if registry.builds.any(&deployment_id) {
            registry
                .builds
                .send(&deployment_id, &to_page("build", text));
        }
    }

    /// Hangs up every line at the end, since HTTP's drain doesn't close upgraded connections.
    /// Signals as soon as something moves, then rests [`MIN_GAP`]; a move meanwhile goes next.
    pub async fn run(&self, cancel: CancellationToken) {
        let mut sweep = tokio::time::interval_at(Instant::now() + SWEEP_EVERY, SWEEP_EVERY);
        sweep.set_missed_tick_behavior(MissedTickBehavior::Delay);
        loop {
            tokio::select! {
                () = cancel.cancelled() => break,
                () = self.inner.wake.notified() => {
                    if cancel.run_until_cancelled(tokio::time::sleep(GATHER)).await.is_none() {
                        break;
                    }
                    self.signal();
                    if cancel.run_until_cancelled(tokio::time::sleep(MIN_GAP)).await.is_none() {
                        break;
                    }
                }
                _ = sweep.tick() => self.registry().leases.sweep(Instant::now()),
            }
        }
        self.inner.shutdown.cancel();
    }

    /// The agent's line may be on another replica: then that one is asked.
    fn watch(&self, server: Uuid) {
        let mut registry = self.registry();
        if !registry.leases.watch(server, Instant::now()) {
            return;
        }
        if registry.agents.any(&server) {
            registry
                .agents
                .send(&server, &to_agent(&watch_message(LEASE)));
        } else {
            self.ask(Ask::Watch { server });
        }
    }

    fn tail(&self, placement: &Placement, backlog: u32, traffic: bool) {
        let mut registry = self.registry();
        if !registry.leases.tail(placement.id, backlog, Instant::now()) {
            return;
        }
        if registry.agents.any(&placement.server_id) {
            let message = tail_message(&placement.container_id, LEASE, backlog);
            registry
                .agents
                .send(&placement.server_id, &to_agent(&message));
        } else {
            self.ask(Ask::Tail {
                placement: placement.id,
                server: placement.server_id,
                container: placement.container_id.clone(),
                backlog,
                traffic,
            });
        }
    }

    /// For a peer: never asks on.
    fn watch_here(&self, server: Uuid) {
        let mut registry = self.registry();
        if registry.leases.watch(server, Instant::now()) {
            registry
                .agents
                .send(&server, &to_agent(&watch_message(LEASE)));
        }
    }

    fn tail_here(&self, placement: &Placement, backlog: u32) {
        let mut registry = self.registry();
        if registry.leases.tail(placement.id, backlog, Instant::now()) {
            let message = tail_message(&placement.container_id, LEASE, backlog);
            registry
                .agents
                .send(&placement.server_id, &to_agent(&message));
        }
    }

    fn watch_traffic(&self, proxies: &[Placement]) {
        self.registry()
            .leases
            .watch_traffic(proxies.iter().map(|p| p.server_id), Instant::now());
    }

    /// Closes the pages whose session has ended, should the signal saying so have been lost.
    async fn check_sessions(&self, cancel: CancellationToken) {
        let mut every = tokio::time::interval(SESSIONS_EVERY);
        every.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Delay);
        loop {
            tokio::select! {
                () = cancel.cancelled() => return,
                _ = every.tick() => {}
            }
            let open: Vec<Uuid> = {
                let registry = self.registry();
                let mut open: Vec<Uuid> = registry
                    .readers
                    .values()
                    .map(|reader| reader.session)
                    .collect();
                open.sort_unstable();
                open.dedup();
                open
            };
            if open.is_empty() {
                continue;
            }
            let live = sqlx::query_scalar::<_, Uuid>("SELECT id FROM sessions WHERE id = ANY($1)")
                .bind(&open)
                .fetch_all(self.store().read())
                .await;
            match live {
                Ok(live) => self.close_readers(|session| !live.contains(&session)),
                Err(err) => {
                    tracing::warn!(
                        error = report(&err),
                        "live: check the sessions of open pages"
                    );
                }
            }
        }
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
}

fn refresh<'a>(lines: impl Iterator<Item = &'a registry::Outbox>) {
    let message = to_page("refresh", true);
    for outbox in lines {
        outbox.send(message.clone());
    }
}

/// The writer flushes what's queued before it hangs up.
fn refuse(outbox: &registry::Outbox) {
    outbox.send(to_agent(&ToNode::Refused));
    outbox.close();
}

fn watch_message(left: Duration) -> ToNode {
    ToNode::Watch {
        seconds: whole_seconds(left),
    }
}

fn tail_message(container: &str, left: Duration, backlog: u32) -> ToNode {
    ToNode::Tail {
        container: container.to_owned(),
        seconds: whole_seconds(left),
        backlog,
    }
}

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/live", get(viewer::serve))
        .route(peers::PEER_PATH, get(peers::serve))
}

pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("live");
    let hub = state.live.clone();
    let cancel = group.token();
    group.spawn(async move { hub.run(cancel).await });
    let hub = state.live.clone();
    let cancel = group.token();
    group.spawn(async move { hub.listen(cancel).await });
    let hub = state.live.clone();
    let cancel = group.token();
    group.spawn(async move { hub.check_sessions(cancel).await });
    let queues = state
        .live
        .inner
        .queues
        .lock()
        .unwrap_or_else(PoisonError::into_inner)
        .take();
    if let Some(Queues { said, asks }) = queues {
        let hub = state.live.clone();
        let cancel = group.token();
        group.spawn(async move { hub.send_signals(said, cancel).await });
        let hub = state.live.clone();
        let cancel = group.token();
        group.spawn(async move { hub.ask_peers(asks, cancel).await });
    }
}
