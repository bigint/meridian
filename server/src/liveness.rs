//! Says when a server goes quiet or comes back, and writes what [`Presence`] heard back to Postgres.
//!
//! [`Presence`]: crate::store::Presence

use std::time::Duration;

use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;

use crate::api::AppState;
use crate::desired::{Started, heard_since, node_heard};
use crate::ingest::{stale_after, stale_at};
use crate::live::Hub;
use crate::live::Topic;
use crate::store::{self, Seen, Store};
use crate::tasks::Tasks;
use crate::world::Worlds;

/// Postgres lags a live server by at most this plus its snapshot interval, and a restart: well under the
/// 45 s that make one stale, so after a crash a live server never looks gone.
const CHECKPOINT_EVERY: Duration = Duration::from_secs(10);
const JUDGE_EVERY: Duration = Duration::from_secs(1);

pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("liveness");
    let (store, hub, world, started, cancel) = (
        state.store.clone(),
        state.live.clone(),
        state.world.clone(),
        state.started,
        group.token(),
    );
    group.spawn(run(store, hub, world, started, cancel));
}

/// Whether the agent and the node count as live, by the rules routes go by.
pub fn judge(seen: Seen, now: OffsetDateTime, started: Started) -> (bool, bool) {
    let window = stale_after(seen.interval);
    let agent = seen.agent.is_some()
        && !stale_at(heard_since(seen.agent, started, window), seen.interval, now);
    (agent, node_heard(seen.node, now, started))
}

async fn run(store: Store, hub: Hub, world: Worlds, started: Started, cancel: CancellationToken) {
    let presence = store.presence().clone();
    if let Err(err) = presence.seed(&store).await {
        tracing::warn!(error = report(&err), "liveness: couldn't read the servers");
    }
    let mut judging = tokio::time::interval(JUDGE_EVERY);
    judging.set_missed_tick_behavior(MissedTickBehavior::Delay);
    let mut checkpoint =
        tokio::time::interval_at(Instant::now() + CHECKPOINT_EVERY, CHECKPOINT_EVERY);
    checkpoint.set_missed_tick_behavior(MissedTickBehavior::Delay);
    loop {
        tokio::select! {
            () = cancel.cancelled() => break,
            _ = judging.tick() => {
                let now = store::now();
                // Routes and private names follow liveness.
                let flipped = presence.flips(|seen| judge(seen, now, started));
                if !flipped.is_empty() {
                    let now = world.now();
                    hub.publish(flipped.iter().flat_map(|id| Topic::server(&now, *id)));
                    world.nudge();
                }
            }
            _ = checkpoint.tick() => {
                write_back(&store).await;
                // Other replicas hear other servers: take what they wrote back.
                if let Err(err) = presence.seed(&store).await {
                    tracing::warn!(error = report(&err), "liveness: couldn't read the servers");
                }
            }
        }
    }
    // The next start tells when this one went down from these times.
    write_back(&store).await;
}

async fn write_back(store: &Store) {
    if let Err(err) = store.presence().write_back(store).await {
        tracing::warn!(
            error = report(&err),
            "liveness: couldn't write presence back"
        );
    }
}
