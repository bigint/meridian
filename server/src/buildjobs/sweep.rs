//! Builds whose builder went away: given back to the queue at start, or
//! when their builder asks for another, or failed while Meridian runs.

use std::time::Duration;
use uuid::Uuid;

use meridian_proto::build::BUILDER_QUIET_AFTER;
use sqlx::PgConnection;
use time::OffsetDateTime;

use crate::store::Store;

/// How long a claimed build may go without a log line or a heartbeat
/// before Meridian, starting up, gives it back to the queue.
pub const STALE_AFTER: Duration = Duration::from_mins(2);
/// How often Meridian looks for quiet builds.
pub const SWEEP_EVERY: Duration = Duration::from_mins(1);

/// A quiet build's error, and its log's last line.
const QUIET: &str = "The builder stopped answering.";
/// The error of a build its builder left for another, and its log's last
/// line.
const LEFT: &str = "The builder started another build without finishing this one.";

/// Fails every build whose builder hasn't posted a log line or a heartbeat
/// for [`BUILDER_QUIET_AFTER`] before `now`, and says how many. The clock
/// starts no sooner than `up`, when Meridian started: a builder that kept
/// building while Meridian was down gets as long to reach it again. The
/// service's active deployment keeps serving.
pub async fn fail_quiet_builds(
    store: &Store,
    up: OffsetDateTime,
    now: OffsetDateTime,
) -> Result<u64, sqlx::Error> {
    let before = now - BUILDER_QUIET_AFTER;
    let line = format!("{QUIET}\n");
    let mut tx = store.write().await?;
    let failed = sqlx::query(
        "UPDATE deployments SET status = 'failed', error = $1, build_log = build_log || $2,
           finished_at = $3
         WHERE status = 'building' AND GREATEST(COALESCE(heard_at, started_at), $4) < $5",
    )
    .bind(QUIET)
    .bind(&line)
    .bind(now)
    .bind(up)
    .bind(before)
    .execute(&mut *tx)
    .await?
    .rows_affected();
    tx.commit().await?;
    Ok(failed)
}

/// Gives back to the queue every build a builder claimed more than
/// [`STALE_AFTER`] before `now`, never wrote a line for, and hasn't sent a
/// heartbeat for in as long: a builder still pulling or cloning keeps its
/// build. Meridian runs it as it starts, before any quiet build can fail.
/// Says how many went back.
pub async fn requeue_stale(store: &Store, now: OffsetDateTime) -> Result<u64, sqlx::Error> {
    let before = now - STALE_AFTER;
    let mut tx = store.write().await?;
    let stale = sqlx::query_scalar::<_, Uuid>(
        "SELECT id FROM deployments
         WHERE status = 'building' AND started_at < $1 AND build_log = ''
           AND (heard_at IS NULL OR heard_at < $1)",
    )
    .bind(before)
    .fetch_all(&mut *tx)
    .await?;
    let requeued = give_back(&mut tx, &stale, now).await?;
    tx.commit().await?;
    Ok(requeued)
}

/// Lets go of every build `builder` claimed and is still building. A
/// builder runs one build at a time, and asks for another only once it is
/// done with the last, so a claim's answer it never got, or a build it was
/// running when it restarted, is one it will never finish. One it never
/// wrote a line for goes back to the queue; one it did fails. Says whether
/// any changed. Pass a write transaction.
pub(super) async fn let_go(
    conn: &mut PgConnection,
    builder: Uuid,
    now: OffsetDateTime,
) -> Result<bool, sqlx::Error> {
    let line = format!("{LEFT}\n");
    let failed = sqlx::query(
        "UPDATE deployments SET status = 'failed', error = $1, build_log = build_log || $2,
           finished_at = $3
         WHERE status = 'building' AND builder_id = $4 AND build_log != ''",
    )
    .bind(LEFT)
    .bind(&line)
    .bind(now)
    .bind(builder)
    .execute(&mut *conn)
    .await?
    .rows_affected();
    let unstarted = sqlx::query_scalar::<_, Uuid>(
        "SELECT id FROM deployments WHERE status = 'building' AND builder_id = $1",
    )
    .bind(builder)
    .fetch_all(&mut *conn)
    .await?;
    give_back(conn, &unstarted, now).await?;
    Ok(failed > 0 || !unstarted.is_empty())
}

/// Gives the building deployments `ids` back to the queue, as never
/// claimed, and says how many went back. One whose service has a newer
/// deployment on its way or live is cancelled instead: it would only be
/// replaced, and the queue holds at most one deployment of a service, the
/// newest.
async fn give_back(
    conn: &mut PgConnection,
    ids: &[Uuid],
    now: OffsetDateTime,
) -> Result<u64, sqlx::Error> {
    if ids.is_empty() {
        return Ok(0);
    }
    sqlx::query(
        "UPDATE deployments d SET status = 'cancelled', finished_at = $2
         WHERE d.id = ANY($1) AND d.status = 'building'
           AND EXISTS (
             SELECT 1 FROM deployments n
             WHERE n.service_id = d.service_id AND n.id > d.id
               AND n.status IN ('queued', 'building', 'deploying', 'active'))",
    )
    .bind(ids)
    .bind(now)
    .execute(&mut *conn)
    .await?;
    let requeued = sqlx::query(
        "UPDATE deployments SET status = 'queued', started_at = NULL, builder_id = NULL,
           build_log = '', build_log_cut = false, heard_at = NULL
         WHERE id = ANY($1) AND status = 'building'",
    )
    .bind(ids)
    .execute(&mut *conn)
    .await?
    .rows_affected();
    Ok(requeued)
}
