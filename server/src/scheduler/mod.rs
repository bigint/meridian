//! Meridian's recurring work, in the server's own process: deleting expired
//! sessions, trimming old deployments and asking GitHub to send again the
//! pushes it couldn't deliver every hour, polling image registries for new
//! images every minute, settling
//! deployments no node's report moves every 15 seconds, and failing builds
//! whose builder went quiet every minute, after giving builds claimed before
//! a restart back to the queue.
//!
//! Each job runs at once and then on its own interval, never overlapping
//! itself, until shutdown; one that panics is logged and runs again at its
//! next tick. Settling deployments at once is safe: it counts nodes'
//! silence and deployments' waits from no earlier than this process's
//! start (`AppState::started`), so nothing times out before the nodes are
//! back. The scheduler's group is cancelled before HTTP drains, so no
//! job starts while requests finish.
//!
//! Background: [`spawn`], in the "scheduler" group.

use std::future::Future;
use std::time::Duration;

use meridian_proto::runtime::report;
use tokio_util::sync::CancellationToken;

use crate::api::AppState;
use crate::tasks::{Group, Tasks};
use crate::{buildjobs, deployments, desired, github, store};

/// How often expired sessions are deleted.
pub const SESSIONS_EVERY: Duration = Duration::from_hours(1);
/// How often old deployments are trimmed.
pub const TRIM_EVERY: Duration = Duration::from_hours(1);
/// How long after start GitHub is first asked for missed deliveries.
const REDELIVER_AFTER: Duration = Duration::from_mins(1);

/// Starts the scheduled jobs in the "scheduler" group.
pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("scheduler");

    every(group, "delete expired sessions", SESSIONS_EVERY, {
        let state = state.clone();
        move || {
            let auth = state.auth.clone();
            async move {
                match auth.delete_expired_sessions().await {
                    Ok(0) => {}
                    Ok(count) => tracing::info!(count, "deleted expired sessions"),
                    Err(err) => tracing::error!(error = report(&err), "delete expired sessions"),
                }
            }
        }
    });

    every(group, "trim history", TRIM_EVERY, {
        let state = state.clone();
        move || {
            let store = state.store.clone();
            async move {
                match deployments::trim(&store).await {
                    Ok(0) => {}
                    Ok(count) => tracing::info!(count, "trimmed old deployments"),
                    Err(err) => tracing::warn!(error = report(&err), "trim old deployments"),
                }
            }
        }
    });
    // A minute in, so Meridian is listening when GitHub sends them.
    every_after(
        group,
        "redeliver missed pushes",
        REDELIVER_AFTER,
        github::REDELIVER_EVERY,
        {
            let state = state.clone();
            move || redeliver(state.clone())
        },
    );

    every(group, "poll image tags", github::POLL_INTERVAL, {
        let state = state.clone();
        move || {
            let state = state.clone();
            async move {
                if let Err(err) = github::poll_images(&state).await {
                    tracing::warn!(error = report(&err), "poll image tags");
                }
            }
        }
    });

    every(group, "settle deployments", desired::SWEEP_EVERY, {
        let state = state.clone();
        move || {
            let state = state.clone();
            async move {
                match desired::sweep(&state.store, store::now(), state.started).await {
                    Ok(false) => {}
                    Ok(true) => state.changed(),
                    Err(err) => tracing::warn!(error = report(&err), "settle deployments"),
                }
            }
        }
    });

    // A build claimed before a restart and never heard from goes back to
    // the queue before the sweep can fail it.
    let requeued = {
        let store = state.store.clone();
        async move {
            match buildjobs::requeue_stale(&store, store::now()).await {
                Ok(0) => {}
                Ok(count) => tracing::info!(count, "requeued stale builds"),
                Err(err) => tracing::error!(error = report(&err), "requeue stale builds"),
            }
        }
    };
    // A build is quiet no sooner than its timeout after Meridian started:
    // its builder may have kept building while Meridian was down.
    let up = state.started.at;
    let sweep = {
        let state = state.clone();
        move || {
            let state = state.clone();
            async move {
                match buildjobs::fail_quiet_builds(&state.store, up, store::now()).await {
                    Ok(0) => {}
                    Ok(count) => {
                        tracing::info!(count, "failed quiet builds");
                        state.live.changed();
                    }
                    Err(err) => tracing::warn!(error = report(&err), "fail quiet builds"),
                }
            }
        }
    };
    let cancel = group.token();
    group.spawn(async move {
        requeued.await;
        run(cancel, "fail quiet builds", buildjobs::SWEEP_EVERY, sweep).await;
    });
}

/// Asks GitHub to send again the deliveries Meridian missed.
async fn redeliver(state: AppState) {
    match github::redeliver_missed(&state).await {
        Ok(0) => {}
        Ok(count) => tracing::info!(count, "asked GitHub to send missed deliveries again"),
        Err(err) => tracing::warn!(error = report(&err), "redeliver missed pushes"),
    }
}

/// Runs `job` in `group` now and every `period` until the group stops.
fn every<F, Fut>(group: &Group, name: &'static str, period: Duration, job: F)
where
    F: Fn() -> Fut + Send + 'static,
    Fut: Future<Output = ()> + Send + 'static,
{
    group.spawn(run(group.token(), name, period, job));
}

/// [`every`], but first after `delay`.
fn every_after<F, Fut>(group: &Group, name: &'static str, delay: Duration, period: Duration, job: F)
where
    F: Fn() -> Fut + Send + 'static,
    Fut: Future<Output = ()> + Send + 'static,
{
    let cancel = group.token();
    group.spawn(async move {
        tokio::select! {
            () = cancel.cancelled() => {}
            () = tokio::time::sleep(delay) => run(cancel, name, period, job).await,
        }
    });
}

/// Runs `job` now and every `period` until `cancel`. A run that outlasts its
/// period delays the next tick instead of overlapping. Each run is its own
/// task, so a panic in it ends that run, not the schedule; cancelling stops
/// a run in progress.
async fn run<F, Fut>(cancel: CancellationToken, name: &'static str, period: Duration, job: F)
where
    F: Fn() -> Fut + Send + 'static,
    Fut: Future<Output = ()> + Send + 'static,
{
    let mut tick = tokio::time::interval(period);
    tick.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Delay);
    loop {
        tokio::select! {
            () = cancel.cancelled() => return,
            _ = tick.tick() => {}
        }
        let mut running = tokio::spawn(job());
        tokio::select! {
            () = cancel.cancelled() => {
                running.abort();
                return;
            }
            done = &mut running => {
                if let Err(err) = done
                    && err.is_panic()
                {
                    tracing::error!(task = name, "scheduled task panicked");
                }
            }
        }
    }
}
