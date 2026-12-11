//! Old rows stay while active, on a node, holding a registry image, or the newest with a volume.

use sqlx::PgConnection;

use crate::store::Store;

pub const KEEP: i64 = 100;
const BATCH: i64 = 500;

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
                    settings -> 'volume' ->> 'path' IS NOT NULL AS volume,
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
                  AND v.settings -> 'volume' ->> 'path' IS NOT NULL))
           ORDER BY d.id LIMIT $2
         )",
    )
    .bind(KEEP)
    .bind(BATCH)
    .execute(conn)
    .await?;
    Ok(done.rows_affected())
}
