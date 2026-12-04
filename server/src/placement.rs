//! Decides which node runs a service.

use sqlx::PgConnection;

use crate::servers;
use crate::store::{self, Store};

#[derive(Debug, thiserror::Error)]
pub enum PlacementError {
    #[error("placement: there is no node to run the service on; add one from Servers")]
    NoNode,
    #[error("placement: no such service")]
    NoService,
    #[error("placement")]
    Store(#[from] sqlx::Error),
}

/// The node that runs the service. It keeps the service where it is while
/// that server is not deleted and still a node. Otherwise it picks the live
/// node with the most free memory at its last snapshot (a node that never
/// said counts as none free; ties go to the lowest id) and stores it. The
/// global write lock is taken only to move it.
pub async fn place(store: &Store, service_id: i64) -> Result<i64, PlacementError> {
    let mut conn = store.read().acquire().await?;
    if let Some(id) = kept(&mut conn, service_id).await? {
        return Ok(id);
    }
    drop(conn);
    let mut tx = store.write().await?;
    // Read again under the lock: another writer may have placed it since.
    if let Some(id) = kept(&mut tx, service_id).await? {
        return Ok(id);
    }
    let nodes = servers::live_nodes(&mut *tx).await?;
    // The first of the most free: max_by_key keeps the last of equals, so
    // walk from the highest id down.
    let best = nodes
        .iter()
        .rev()
        .max_by_key(|n| n.memory_free.unwrap_or(0))
        .ok_or(PlacementError::NoNode)?;
    let now = store::now();
    sqlx::query("UPDATE services SET server_id = $1, updated_at = $2 WHERE id = $3")
        .bind(best.id)
        .bind(now)
        .bind(service_id)
        .execute(&mut *tx)
        .await?;
    tx.commit().await?;
    Ok(best.id)
}

/// The live node the service is already on, if it is on one.
async fn kept(conn: &mut PgConnection, service_id: i64) -> Result<Option<i64>, PlacementError> {
    let current =
        sqlx::query_scalar::<_, Option<i64>>("SELECT server_id FROM services WHERE id = $1")
            .bind(service_id)
            .fetch_optional(&mut *conn)
            .await?
            .ok_or(PlacementError::NoService)?;
    let Some(id) = current else { return Ok(None) };
    let live = servers::get(&mut *conn, id)
        .await?
        .is_some_and(|s| s.is_live_node());
    Ok(live.then_some(id))
}
