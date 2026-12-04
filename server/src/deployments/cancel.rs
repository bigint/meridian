//! Cancelling a deployment before it has an image.

use time::OffsetDateTime;

use super::row::{self, Deployment};
use super::{DeployError, Status};
use crate::store::Store;

/// Stops a queued or building deployment. A builder hears so at its next
/// log write.
pub async fn cancel(
    store: &Store,
    deployment_id: i64,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let deployment = row::get(&mut *tx, deployment_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    if !matches!(deployment.status, Status::Queued | Status::Building) {
        return Err(DeployError::NotCancellable);
    }
    row::set_status(&mut *tx, deployment.id, Status::Cancelled, None, now).await?;
    let cancelled = row::get(&mut *tx, deployment.id)
        .await?
        .ok_or(DeployError::NotFound)?;
    tx.commit().await?;
    Ok(cancelled)
}
