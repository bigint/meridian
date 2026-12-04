//! Owned by server-live: the live hub, for what Meridian never stores: live
//! stats, container logs, traffic, build logs and page refreshes. Agents
//! hold one WebSocket each at `GET /agent/live` (the `meridian-agent.v1`
//! frames, in `meridian-proto`); browsers hold one per stream at `GET
//! /live`. Leases tell an agent to stream only while a page reads, so a
//! quiet fleet sends nothing. Everything is in memory: state lost on restart
//! is state nobody needed.
//!
//! Each connection is a task with an outbox (a bounded channel; a slow
//! reader loses messages rather than holding anyone up). The hub routes
//! between them through one registry of who reads what, behind a mutex held
//! for a few map operations at a time and never across an await. Page
//! refreshes go out on a `watch` channel, at most once per
//! [`REFRESH_EVERY`].
//!
//! # `/live`
//!
//! The query names one stream, and the page sends `renew` every
//! [`RENEW_EVERY`] while it is open:
//!
//! - `stream=refresh`: `{"data":true,"type":"refresh"}` when something a
//!   page shows changed.
//! - `stream=build&deployment_id=N`: `{"data":"<text>","type":"build"}`.
//! - `stream=stats&server_id=N`: `{"data":{"containers":[…],"host":{…}},
//!   "type":"stats"}`.
//! - `stream=logs&grant=G`: `{"data":{<batch>,"source":<placement>},
//!   "type":"logs"}`.
//! - `stream=traffic&grant=G`: `{"data":{"container":…,"source":…,…},
//!   "type":"traffic"}`.
//!
//! Every stream opens with `{"type":"confirm"}`. Signed out is 401, a bad
//! grant 403 and an unknown stream or subject 404, each before the upgrade
//! (the page asks once more without upgrading to learn why it failed).
//!
//! # Grants
//!
//! A logs or traffic page streams with the grant its JSON carried (signed by
//! [`Grants`], for the signed-in user, lasting [`GRANT_LASTS`]). The grant's
//! subject is exactly what the page shows:
//!
//! - `["logs", "<placement id>", …]`: one to [`MAX_PLACEMENTS`] placement
//!   ids, in decimal.
//! - `["traffic", "fleet"]`: the Traffic page ([`FLEET`]).
//!
//! [`Hub::service_logs`], [`Hub::placement_logs`], [`Hub::project_logs`]
//! and [`Hub::fleet_traffic`] build the logs and traffic pages' JSON with
//! these grants, for the endpoints in `api::logs`.
//!
//! # Interface others use, all cheap and non-blocking
//!
//! - [`Hub::changed`]: after any write a page shows (`AppState::changed`
//!   also kicks the Cloudflare reconciler).
//! - [`Hub::disconnect_token`]: a revoked agent token's lines hang up.
//! - [`Hub::end_session`], [`Hub::end_other_sessions`]: a signed-out
//!   session's streams close at once, not at their next reconnect.
//! - [`Hub::build_log`]: a build's log text, to the pages watching it.
//! - [`Hub::grants`]: what a page may stream.
//!
//! Routes: `GET /agent/live` and `GET /live` in [`routes`], outside
//! `openapi.yaml`.

mod agent;
pub(crate) mod frames;
mod pages;
mod registry;
mod socket;
mod traffic;
mod viewer;

use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use axum::Router;
use axum::routing::get;
use meridian_proto::agent::line::ServerMessage;
use tokio::sync::watch;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;

use self::frames::{to_agent, to_page};
pub use self::pages::PagesError;
use self::registry::{ConnId, LEASE, Registry, whole_seconds};
pub use self::traffic::FLEET;
use crate::api::AppState;
pub use crate::auth::grants::{GRANT_LASTS, Grants};
use crate::store::Store;
use crate::tasks::Tasks;

/// How often a page says it is still open: `RENEW_EVERY` in
/// `web/lib/live.ts` must match.
pub const RENEW_EVERY: Duration = Duration::from_secs(10);
/// How long a quiet page keeps its leases: a hidden tab's timers slow down.
pub const SILENCE: Duration = Duration::from_secs(75);
/// The least time between two refreshes sent to pages.
pub const REFRESH_EVERY: Duration = Duration::from_secs(2);
/// The most containers one page reads at once.
pub const MAX_PLACEMENTS: usize = 20;
/// [`MAX_PLACEMENTS`] as a query's `LIMIT` binds it.
fn placements_limit() -> i64 {
    i64::try_from(MAX_PLACEMENTS).unwrap_or(i64::MAX)
}
/// How often lapsed leases are forgotten.
const SWEEP_EVERY: Duration = Duration::from_mins(1);

/// A container someone reads, as the hub needs it.
#[derive(Clone, Debug, PartialEq, Eq, sqlx::FromRow)]
pub struct Placement {
    pub id: i64,
    pub server_id: i64,
    pub container_id: String,
}

/// The live hub. Cloning it is cheap: clones share the connections.
#[derive(Clone, Debug)]
pub struct Hub {
    inner: Arc<Inner>,
}

#[derive(Debug)]
struct Inner {
    store: Store,
    grants: Grants,
    /// Bumped on every change; [`Hub::run`] turns it into refreshes.
    changes: watch::Sender<u64>,
    /// Bumped once per [`REFRESH_EVERY`] at most, when `changes` moved;
    /// every refresh stream sends one message per bump.
    refreshes: watch::Sender<u64>,
    /// Who reads what. A mutex rather than a task of its own: connections
    /// fan out to many readers from many tasks, each in a few map
    /// operations, and nothing awaits while holding it.
    registry: Mutex<Registry>,
    /// Cancelled at shutdown: every connection's outbox closes with it.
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

    /// The database the hub reads placements and servers from.
    pub fn store(&self) -> &Store {
        &self.inner.store
    }

    /// The signer of the grants `/live` accepts.
    pub fn grants(&self) -> &Grants {
        &self.inner.grants
    }

    /// Tells every open page that something it may show moved. Bursts are
    /// coalesced into one refresh.
    pub fn changed(&self) {
        self.inner.changes.send_modify(|n| *n = n.wrapping_add(1));
    }

    /// Hangs up the agent lines that authenticated with the token, once it
    /// is revoked, rather than at their next recheck.
    pub fn disconnect_token(&self, token_id: i64) {
        let lines: Vec<_> = self.registry().tokens.members(&token_id).cloned().collect();
        for outbox in lines {
            refuse(outbox);
        }
    }

    /// Closes the browser streams of a session that ended.
    pub fn end_session(&self, session_id: i64) {
        self.close_readers(|_, session| session == session_id);
    }

    /// Closes the browser streams of the user's other sessions, after a
    /// password change ended them.
    pub fn end_other_sessions(&self, user_id: i64, keep_session_id: i64) {
        self.close_readers(|user, session| user == user_id && session != keep_session_id);
    }

    /// Sends a build's new log text to the pages that watch the deployment.
    pub fn build_log(&self, deployment_id: i64, text: &str) {
        let registry = self.registry();
        if registry.builds.any(&deployment_id) {
            registry
                .builds
                .send(&deployment_id, &to_page("build", text));
        }
    }

    /// Runs the hub until `cancel`: sends refreshes and forgets lapsed
    /// leases, then hangs up every line, since upgraded connections aren't
    /// closed by HTTP's drain.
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

    /// Tells a server's agent to stream stats for a lease, at most once per
    /// renew gap however many pages watch.
    fn watch(&self, server: i64) {
        let mut registry = self.registry();
        if registry.leases.watch(server, Instant::now()) {
            registry
                .agents
                .send(&server, &to_agent(&watch_message(LEASE)));
        }
    }

    /// Tells a container's agent to follow it for a lease, starting with
    /// `backlog` past lines.
    fn tail(&self, placement: &Placement, backlog: u32) {
        let mut registry = self.registry();
        if registry.leases.tail(placement.id, backlog, Instant::now()) {
            let message = tail_message(&placement.container_id, LEASE, backlog);
            registry
                .agents
                .send(&placement.server_id, &to_agent(&message));
        }
    }

    /// Marks a subject's traffic, and its proxies' servers, as read.
    fn watch_traffic(&self, subject: &str, proxies: &[Placement]) {
        self.registry().leases.watch_traffic(
            subject,
            proxies.iter().map(|p| p.server_id),
            Instant::now(),
        );
    }

    fn close_readers(&self, matches: impl Fn(i64, i64) -> bool) {
        for reader in self.registry().readers.values() {
            if matches(reader.user, reader.session) {
                reader.outbox.close();
            }
        }
    }

    fn registry(&self) -> MutexGuard<'_, Registry> {
        // A panic while holding the lock leaves maps that are still
        // well-formed; carrying on beats taking every live page down.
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

/// Tells an agent not to come back, then hangs up once the message has had
/// a moment to go out.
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

/// `GET /agent/live` and `GET /live`.
pub fn routes() -> Router<AppState> {
    Router::new()
        .route(meridian_proto::agent::line::LINE_PATH, get(agent::serve))
        .route("/live", get(viewer::serve))
}

/// Runs the hub in the "live" group.
pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("live");
    let hub = state.live.clone();
    let cancel = group.token();
    group.spawn(async move { hub.run(cancel).await });
}
