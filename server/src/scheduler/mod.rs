//! Settling at once is safe: silences and waits count from when this replica took the lead, not earlier.

use std::future::Future;
use std::time::Duration;

use meridian_proto::runtime::report;
use tokio_util::sync::CancellationToken;

use crate::api::AppState;
use crate::tasks::{Group, Tasks};
use crate::{buildjobs, deployments, desired, github, store};

pub const SESSIONS_EVERY: Duration = Duration::from_hours(1);
pub const TRIM_EVERY: Duration = Duration::from_hours(1);
const REDELIVER_AFTER: Duration = Duration::from_mins(1);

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

    // Silences count from when this replica took the lead too: while Postgres was out of reach,
    // or another replica led, nodes spoke to replicas that couldn't write it down.
    let led = std::sync::Arc::new(tokio::sync::OnceCell::new());
    every(group, "settle deployments", desired::SWEEP_EVERY, {
        let state = state.clone();
        move || {
            let (state, led) = (state.clone(), led.clone());
            async move {
                let started = led
                    .get_or_try_init(|| desired::Started::now(state.store.read()))
                    .await;
                let started = match started {
                    Ok(started) => *started,
                    Err(err) => {
                        tracing::warn!(error = report(&err), "settle deployments");
                        return;
                    }
                };
                match desired::sweep(&state.store, store::now(), started).await {
                    Ok(false) => {}
                    // The feed tells the pages: deployments are in it.
                    Ok(true) => state.cloudflare.kick(),
                    Err(err) => tracing::warn!(error = report(&err), "settle deployments"),
                }
            }
        }
    });

    sweep_builds(state, group);
}

fn sweep_builds(state: &AppState, group: &Group) {
    // Requeue builds claimed before a restart before the sweep can fail them.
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
    // Its builder may have kept building while Meridian was down.
    let up = state.started.at;
    let sweep = {
        let state = state.clone();
        move || {
            let state = state.clone();
            async move {
                match buildjobs::fail_quiet_builds(&state.store, up, store::now()).await {
                    Ok(0) => {}
                    // The feed tells the pages: deployments are in it.
                    Ok(count) => tracing::info!(count, "failed quiet builds"),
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

async fn redeliver(state: AppState) {
    match github::redeliver_missed(&state).await {
        Ok(0) => {}
        Ok(count) => tracing::info!(count, "asked GitHub to send missed deliveries again"),
        Err(err) => tracing::warn!(error = report(&err), "redeliver missed pushes"),
    }
}

fn every<F, Fut>(group: &Group, name: &'static str, period: Duration, job: F)
where
    F: Fn() -> Fut + Send + 'static,
    Fut: Future<Output = ()> + Send + 'static,
{
    group.spawn(run(group.token(), name, period, job));
}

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

// A slow run delays the next tick; each run is its own task, so a panic ends only that run.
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
