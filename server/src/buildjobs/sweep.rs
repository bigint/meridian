use std::time::Duration;
use uuid::Uuid;

use meridian_proto::build::BUILDER_QUIET_AFTER;
use sqlx::PgConnection;
use time::OffsetDateTime;

use crate::deployments::build_log;
use crate::store::Store;

pub const STALE_AFTER: Duration = Duration::from_mins(2);
pub const SWEEP_EVERY: Duration = Duration::from_mins(1);

const QUIET: &str = "The builder stopped answering.";
const LEFT: &str = "The builder stopped running this build.";

/// The clock starts no sooner than `up`, so a builder that kept building while Meridian was down gets as long again.
pub async fn fail_quiet_builds(
    store: &Store,
    up: OffsetDateTime,
    now: OffsetDateTime,
) -> Result<u64, sqlx::Error> {
    let before = now - BUILDER_QUIET_AFTER;
    let line = format!("{QUIET}\n");
    let mut tx = store.write().await?;
    let failed = sqlx::query_scalar::<_, Uuid>(
        "UPDATE deployments SET status = 'failed', error = $1, finished_at = $2
         WHERE status = 'building' AND GREATEST(COALESCE(heard_at, started_at), $3) < $4
         RETURNING id",
    )
    .bind(QUIET)
    .bind(now)
    .bind(up)
    .bind(before)
    .fetch_all(&mut *tx)
    .await?;
    build_log::append(&mut tx, &failed, &line).await?;
    tx.commit().await?;
    Ok(failed.len() as u64)
}

/// A builder still pulling or cloning keeps its build; runs at start, before any quiet build can fail.
pub async fn requeue_stale(store: &Store, now: OffsetDateTime) -> Result<u64, sqlx::Error> {
    let before = now - STALE_AFTER;
    let mut tx = store.write().await?;
    let stale = sqlx::query_scalar::<_, Uuid>(
        "SELECT id FROM deployments
         WHERE status = 'building' AND started_at < $1 AND build_log_bytes = 0
           AND (heard_at IS NULL OR heard_at < $1)",
    )
    .bind(before)
    .fetch_all(&mut *tx)
    .await?;
    let requeued = give_back(&mut tx, &stale, now).await?;
    tx.commit().await?;
    Ok(requeued)
}

/// Any build it holds but no longer runs will never finish: one whose answer it never got, or one from before it restarted.
pub(super) async fn let_go(
    conn: &mut PgConnection,
    builder: Uuid,
    running: &[Uuid],
    now: OffsetDateTime,
) -> Result<bool, sqlx::Error> {
    let line = format!("{LEFT}\n");
    let failed = sqlx::query_scalar::<_, Uuid>(
        "UPDATE deployments SET status = 'failed', error = $1, finished_at = $2
         WHERE status = 'building' AND builder_id = $3 AND build_log_bytes > 0
           AND NOT (id = ANY($4))
         RETURNING id",
    )
    .bind(LEFT)
    .bind(now)
    .bind(builder)
    .bind(running)
    .fetch_all(&mut *conn)
    .await?;
    build_log::append(&mut *conn, &failed, &line).await?;
    let unstarted = sqlx::query_scalar::<_, Uuid>(
        "SELECT id FROM deployments
         WHERE status = 'building' AND builder_id = $1 AND NOT (id = ANY($2))",
    )
    .bind(builder)
    .bind(running)
    .fetch_all(&mut *conn)
    .await?;
    give_back(conn, &unstarted, now).await?;
    Ok(!failed.is_empty() || !unstarted.is_empty())
}

/// One with something newer on its way or live is cancelled instead: the queue holds only a service's newest.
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
    let requeued = sqlx::query_scalar::<_, Uuid>(
        "UPDATE deployments SET status = 'queued', started_at = NULL, builder_id = NULL,
           build_log_bytes = 0, build_log_cut = false, heard_at = NULL
         WHERE id = ANY($1) AND status = 'building'
         RETURNING id",
    )
    .bind(ids)
    .fetch_all(&mut *conn)
    .await?;
    build_log::clear(&mut *conn, &requeued).await?;
    Ok(requeued.len() as u64)
}
