//! A full queue answers 429, so a burst never blocks requests or grows memory.

mod apply;
mod handler;
mod placements;
mod snapshot;

use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;
use uuid::Uuid;

use axum::Router;
use axum::routing::post;
use meridian_proto::agent::snapshot::{INTERVAL, SNAPSHOTS_PATH};
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio::sync::mpsc;
use tokio_util::sync::CancellationToken;

use self::apply::{IngestError, apply, check};
use self::snapshot::Snapshot;
use crate::api::AppState;
use crate::live::{Hub, Topic};
use crate::servers::Server;
use crate::store::Store;
use crate::tasks::Tasks;

/// Three missed snapshots.
pub const STALE_AFTER: Duration = INTERVAL.saturating_mul(3);
pub const RECLAIM_AFTER: Duration = Duration::from_mins(10);
pub const QUEUE_SIZE: usize = 4000;
// One runner per shard; a token always lands on the same one, so its snapshots apply in order.
const SHARDS: usize = 4;

pub fn stale(server: &Server, now: OffsetDateTime) -> bool {
    stale_at(server.last_seen_at, now)
}

pub fn stale_at(last_seen_at: Option<OffsetDateTime>, now: OffsetDateTime) -> bool {
    silent_for(last_seen_at, STALE_AFTER, now)
}

pub fn reclaimable(server: &Server, now: OffsetDateTime) -> bool {
    silent_for(server.last_seen_at, RECLAIM_AFTER, now)
}

fn silent_for(last_seen_at: Option<OffsetDateTime>, quiet: Duration, now: OffsetDateTime) -> bool {
    last_seen_at.is_some_and(|seen| {
        time::Duration::try_from(quiet)
            .ok()
            .and_then(|quiet| now.checked_sub(quiet))
            .is_some_and(|cutoff| seen < cutoff)
    })
}

pub fn is_ip(host: &str) -> bool {
    if host.is_empty() {
        return false;
    }
    host.chars()
        .all(|c| c.is_ascii_digit() || c == '.' || c == ':')
        || host.parse::<std::net::IpAddr>().is_ok()
}

#[derive(Debug)]
struct Job {
    snapshot: Snapshot,
    token_id: Uuid,
}

#[derive(Clone, Debug)]
pub struct Queue {
    shards: Vec<mpsc::Sender<Job>>,
    pending: Arc<Mutex<Vec<mpsc::Receiver<Job>>>>,
}

impl Default for Queue {
    fn default() -> Self {
        let (shards, pending) = (0..SHARDS)
            .map(|_| mpsc::channel(QUEUE_SIZE / SHARDS))
            .unzip();
        Self {
            shards,
            pending: Arc::new(Mutex::new(pending)),
        }
    }
}

impl Queue {
    fn push(&self, job: Job) -> bool {
        // UUIDv7 ends in random bits.
        let shard = usize::from(job.token_id.as_bytes()[15]) % self.shards.len();
        self.shards
            .get(shard)
            .is_some_and(|jobs| jobs.try_send(job).is_ok())
    }

    fn take_pending(&self) -> Vec<mpsc::Receiver<Job>> {
        std::mem::take(&mut *self.pending.lock().unwrap_or_else(PoisonError::into_inner))
    }
}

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
            Ok(Some(server)) => {
                hub.publish([Topic::Server(server), Topic::Fleet]);
                // Its region label may have changed, and with it which tunnel it runs.
                hub.kick_cloudflare();
            }
            Ok(None) => {}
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

pub fn routes() -> Router<AppState> {
    Router::new().route(SNAPSHOTS_PATH, post(handler::serve))
}

pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("ingest");
    for jobs in state.ingest.take_pending() {
        let (store, hub, cancel) = (state.store.clone(), state.live.clone(), group.token());
        group.spawn(run(store, hub, jobs, cancel));
    }
}
