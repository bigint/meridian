//! Cancelling a deployment before it has an image.

use sqlx::PgConnection;
use time::OffsetDateTime;
use uuid::Uuid;

use super::DeployError;
use super::row::{self, Deployment};

/// Stops a queued or building deployment. A
/// builder hears so at its next log write. Pass a write transaction.
pub async fn cancel(
    conn: &mut PgConnection,
    deployment_id: Uuid,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let Some(cancelled) = row::cancel(&mut *conn, deployment_id, now).await? else {
        return Err(match row::get(&mut *conn, deployment_id).await? {
            Some(_) => DeployError::NotCancellable,
            None => DeployError::NotFound,
        });
    };
    Ok(cancelled)
}
