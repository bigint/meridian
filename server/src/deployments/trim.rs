//! Trimming old deployments: a service keeps its newest [`KEEP`] rows, and
//! an older one goes once nothing can still need it.
//!
//! An older row stays while it is queued, building, deploying or active;
//! while its builder's registry may still hold its image (built, and not
//! yet pruned there: the row is how the builder learns to delete the tag);
//! while a node reports running it or applying it; or while it is the
//! service's newest with a volume, which says the service's nodes hold one
//! to delete when the service goes.

use sqlx::PgConnection;

use crate::store::Store;

/// How many of a service's newest deployments are kept, whatever became of
/// them.
pub const KEEP: i64 = 100;
/// The most rows one transaction deletes.
const BATCH: i64 = 500;

/// Deletes every deployment no longer needed, a batch per transaction.
/// Returns how many went.
pub async fn trim(store: &Store) -> Result<u64, sqlx::Error> {
    let mut trimmed = 0;
    loop {
        let mut tx = store.write().await?;
        let gone = trim_batch(&mut tx).await?;
        tx.commit().await?;
        trimmed += gone;
        if gone < BATCH.unsigned_abs() {
            return Ok(trimmed);
        }
    }
}

async fn trim_batch(conn: &mut PgConnection) -> Result<u64, sqlx::Error> {
    let done = sqlx::query(
        "DELETE FROM deployments WHERE id IN (
           SELECT d.id FROM (
             SELECT id, service_id, status, builder_id, image_pruned_at,
                    COALESCE(settings ->> 'volume_path', '') <> '' AS volume,
                    row_number() OVER (PARTITION BY service_id ORDER BY id DESC) AS n
               FROM deployments
           ) d
           WHERE d.n > $1
             AND d.status IN ('failed', 'cancelled', 'removed')
             AND (d.builder_id IS NULL OR d.image_pruned_at IS NOT NULL)
             AND NOT EXISTS (SELECT 1 FROM placements p WHERE p.deployment_id = d.id)
             AND NOT EXISTS (SELECT 1 FROM unit_reports u WHERE u.deployment_id = d.id)
             AND NOT (d.volume AND NOT EXISTS (
               SELECT 1 FROM deployments v
                WHERE v.service_id = d.service_id AND v.id > d.id
                  AND COALESCE(v.settings ->> 'volume_path', '') <> ''))
           ORDER BY d.id LIMIT $2
         )",
    )
    .bind(KEEP)
    .bind(BATCH)
    .execute(conn)
    .await?;
    Ok(done.rows_affected())
}
