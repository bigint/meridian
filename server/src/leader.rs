//! Work that must run once however many replicas serve: the one holding a Postgres advisory lock
//! runs it. A replica that dies or loses its connection lets go, and another takes it.

use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;

use crate::api::AppState;
use crate::store::Held;
use crate::tasks::Tasks;
use crate::{cloudflare, scheduler};

/// "merilead"
const LEAD: i64 = 0x6d65_7269_6c65_6164;
/// How often a replica without the lead asks for it, and the leader checks it still has it.
const EVERY: Duration = Duration::from_secs(5);
const STOP_WITHIN: Duration = Duration::from_secs(30);

pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let failed = tasks.failed();
    let group = tasks.group("leader");
    let cancel = group.token();
    let state = state.clone();
    group.spawn(async move { lead(state, failed, cancel).await });
}

async fn lead(state: AppState, failed: CancellationToken, cancel: CancellationToken) {
    let mut said = false;
    loop {
        let held = tokio::select! {
            () = cancel.cancelled() => return,
            held = state.store.try_lead(LEAD) => held,
        };
        match held {
            Ok(Some(held)) => {
                said = false;
                if !run(&state, held, failed.clone(), &cancel).await {
                    return;
                }
            }
            Ok(None) => {}
            Err(err) => {
                if !said {
                    tracing::warn!(error = report(&err), "leader: couldn't ask for the lead");
                    said = true;
                }
            }
        }
        tokio::select! {
            () = cancel.cancelled() => return,
            () = tokio::time::sleep(EVERY) => {}
        }
    }
}

/// False once the replica is stopping.
async fn run(
    state: &AppState,
    mut held: Held,
    failed: CancellationToken,
    cancel: &CancellationToken,
) -> bool {
    tracing::info!("leader: this replica runs the background work");
    let mut jobs = Tasks::sharing(failed);
    scheduler::spawn(state, &mut jobs);
    cloudflare::spawn(state, &mut jobs);
    let stopping = loop {
        tokio::select! {
            () = cancel.cancelled() => break true,
            () = tokio::time::sleep(EVERY) => {}
        }
        // Unanswered, Postgres may already have let go: another replica could be leading.
        match tokio::time::timeout(EVERY, held.check()).await {
            Ok(Ok(())) => {}
            Ok(Err(err)) => {
                tracing::warn!(error = report(&err), "leader: lost the lead");
                break false;
            }
            Err(_) => {
                tracing::warn!("leader: Postgres didn't answer in time; giving up the lead");
                break false;
            }
        }
    };
    jobs.shutdown(Instant::now() + STOP_WITHIN).await;
    held.release().await;
    !stopping
}
