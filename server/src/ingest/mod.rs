//! Owned by server-live: agents' snapshots. `POST /agent/snapshots` takes a
//! snapshot with the agent's bearer token, checks it in the request, and
//! queues it; one task applies the queue, one write transaction per snapshot
//! (the server row, its placements, its collector health, the token's
//! `last_used_at`), then calls `Hub::changed`. A full queue
//! ([`QUEUE_SIZE`]) answers 429, so a burst never blocks requests or grows
//! memory.
//!
//! Interface others use: [`stale`], [`stale_at`], [`stale_after`],
//! [`reclaimable`] and [`is_ip`], pure functions the fleet pages and
//! `servers::short_name` read servers with. [`Queue`] is `AppState::ingest`.
//!
//! Routes: `POST /agent/snapshots` in [`routes`], outside
//! `openapi.yaml`. Background: the queue's applier, in [`spawn`].

mod apply;
mod handler;
mod limit;
mod placements;
mod snapshot;

use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;
use uuid::Uuid;

use axum::Router;
use axum::routing::post;
use meridian_proto::agent::snapshot::{DEFAULT_INTERVAL, SNAPSHOTS_PATH};
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio::sync::mpsc;
use tokio_util::sync::CancellationToken;

use self::apply::{IngestError, apply, check};
use self::snapshot::Snapshot;
use crate::api::AppState;
use crate::live::Hub;
use crate::servers::Server;
use crate::store::Store;
use crate::tasks::Tasks;

/// The least silence that makes a server stale.
pub const STALE_AFTER: Duration = Duration::from_secs(45);
/// The silence after which a new machine may take a server's row.
pub const RECLAIM_AFTER: Duration = Duration::from_mins(10);
/// How many snapshots may wait to be applied.
pub const QUEUE_SIZE: usize = 4000;

/// How long a server reporting every `interval_seconds` may be silent before
/// it is stale: three intervals, and at least [`STALE_AFTER`].
pub fn stale_after(interval_seconds: Option<i64>) -> Duration {
    let interval = interval_seconds
        .and_then(|s| u64::try_from(s).ok())
        .filter(|s| *s > 0)
        .map_or(DEFAULT_INTERVAL, Duration::from_secs);
    interval.saturating_mul(3).max(STALE_AFTER)
}

/// Whether a server that has reported has gone quiet.
pub fn stale(server: &Server, now: OffsetDateTime) -> bool {
    stale_at(server.last_seen_at, server.interval_seconds, now)
}

/// [`stale`] from the two columns it reads, for queries that select only
/// those.
pub fn stale_at(
    last_seen_at: Option<OffsetDateTime>,
    interval_seconds: Option<i64>,
    now: OffsetDateTime,
) -> bool {
    silent_for(last_seen_at, stale_after(interval_seconds), now)
}

/// Whether a server with services on it has been silent long enough for a
/// new machine id to take it: past [`RECLAIM_AFTER`], and stale too, since an
/// agent that reports every 15 minutes is alive between its snapshots.
pub fn reclaimable(server: &Server, now: OffsetDateTime) -> bool {
    let quiet = RECLAIM_AFTER.max(stale_after(server.interval_seconds));
    silent_for(server.last_seen_at, quiet, now)
}

/// Whether a server last seen at `last_seen_at` has been silent for longer
/// than `quiet`; one that never reported hasn't.
fn silent_for(last_seen_at: Option<OffsetDateTime>, quiet: Duration, now: OffsetDateTime) -> bool {
    last_seen_at.is_some_and(|seen| {
        time::Duration::try_from(quiet)
            .ok()
            .and_then(|quiet| now.checked_sub(quiet))
            .is_some_and(|cutoff| seen < cutoff)
    })
}

/// Whether `host` is an IP address rather than a name: only digits, dots
/// and colons, or anything else that parses as one.
pub fn is_ip(host: &str) -> bool {
    if host.is_empty() {
        return false;
    }
    host.chars()
        .all(|c| c.is_ascii_digit() || c == '.' || c == ':')
        || host.parse::<std::net::IpAddr>().is_ok()
}

/// A snapshot waiting to be applied.
#[derive(Debug)]
struct Job {
    snapshot: Snapshot,
    token_id: Uuid,
}

/// The bounded queue snapshots wait in to be applied, and the senders'
/// rate limits. Cloning it is cheap: clones share the queue.
#[derive(Clone, Debug)]
pub struct Queue {
    jobs: mpsc::Sender<Job>,
    /// The applier's end, taken once by [`spawn`].
    pending: Arc<Mutex<Option<mpsc::Receiver<Job>>>>,
    limits: Arc<limit::Windows>,
}

impl Default for Queue {
    fn default() -> Self {
        let (jobs, pending) = mpsc::channel(QUEUE_SIZE);
        Self {
            jobs,
            pending: Arc::new(Mutex::new(Some(pending))),
            limits: Arc::default(),
        }
    }
}

impl Queue {
    pub fn new() -> Self {
        Self::default()
    }

    /// Queues a job, unless the queue is full.
    fn push(&self, job: Job) -> bool {
        self.jobs.try_send(job).is_ok()
    }

    fn take_pending(&self) -> Option<mpsc::Receiver<Job>> {
        self.pending
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .take()
    }
}

/// Applies queued snapshots, one write transaction each, until `cancel`.
async fn run(store: Store, hub: Hub, mut jobs: mpsc::Receiver<Job>, cancel: CancellationToken) {
    loop {
        let job = tokio::select! {
            () = cancel.cancelled() => return,
            job = jobs.recv() => match job {
                Some(job) => job,
                None => return,
            },
        };
        let machine_id = job.snapshot.machine_id.as_str();
        match apply(&store, &job.snapshot, job.token_id).await {
            Ok(true) => hub.changed(),
            Ok(false) => {}
            Err(IngestError::Rejected(reason)) => {
                tracing::info!(machine_id, reason, "snapshot rejected");
            }
            Err(err) => {
                if !cancel.is_cancelled() {
                    tracing::error!(machine_id, error = report(&err), "snapshot failed");
                }
            }
        }
    }
}

/// `POST /agent/snapshots`.
pub fn routes() -> Router<AppState> {
    Router::new().route(SNAPSHOTS_PATH, post(handler::serve))
}

/// Runs the queue's applier in the "ingest" group.
pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("ingest");
    let Some(jobs) = state.ingest.take_pending() else {
        tracing::error!("the snapshot queue's applier is already running");
        return;
    };
    let (store, hub, cancel) = (state.store.clone(), state.live.clone(), group.token());
    group.spawn(run(store, hub, jobs, cancel));
}
