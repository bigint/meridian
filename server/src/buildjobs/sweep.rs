//! Builds whose builder went away: given back to the queue at start, or
//! failed while Meridian runs.

use std::time::Duration;

use time::OffsetDateTime;

use crate::store::Store;

/// How long a claimed build may go without a log line before Meridian,
/// starting up, gives it back to the queue.
pub const STALE_AFTER: Duration = Duration::from_mins(2);
/// How long a build may go without a log line or a heartbeat from its
/// builder before it fails. A builder posts every second, so this is a
/// builder that died or lost the network.
pub const BUILDER_QUIET_AFTER: Duration = Duration::from_mins(10);
/// How often Meridian looks for quiet builds.
pub const SWEEP_EVERY: Duration = Duration::from_mins(1);

/// A quiet build's error, and its log's last line.
const QUIET: &str = "The builder stopped answering.";

/// Fails every build whose builder hasn't posted a log line or a heartbeat
/// for [`BUILDER_QUIET_AFTER`] before `now`, and says how many. The
/// service's active deployment keeps serving.
pub async fn fail_quiet_builds(store: &Store, now: OffsetDateTime) -> Result<u64, sqlx::Error> {
    let at = now.unix_timestamp();
    let before = (now - BUILDER_QUIET_AFTER).unix_timestamp();
    let line = format!("{QUIET}\n");
    let mut tx = store.write().await?;
    let failed = sqlx::query!(
        "UPDATE deployments SET status = 'failed', error = ?, build_log = build_log || ?,
           finished_at = ?
         WHERE status = 'building'
           AND (heard_at < ? OR (heard_at IS NULL AND started_at < ?))",
        QUIET,
        line,
        at,
        before,
        before
    )
    .execute(&mut *tx)
    .await?
    .rows_affected();
    tx.commit().await?;
    Ok(failed)
}

/// Gives back to the queue every build a builder claimed more than
/// [`STALE_AFTER`] before `now` and never wrote a line for. Meridian runs it
/// as it starts, before any quiet build can fail.
pub async fn requeue_stale(store: &Store, now: OffsetDateTime) -> Result<u64, sqlx::Error> {
    let before = (now - STALE_AFTER).unix_timestamp();
    let mut tx = store.write().await?;
    let requeued = sqlx::query!(
        "UPDATE deployments SET status = 'queued', started_at = NULL, builder_id = NULL,
           build_log = '', build_log_cut = 0, heard_at = NULL
         WHERE status = 'building' AND started_at < ? AND build_log = ''",
        before
    )
    .execute(&mut *tx)
    .await?
    .rows_affected();
    tx.commit().await?;
    Ok(requeued)
}
