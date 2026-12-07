use sqlx::PgConnection;
use time::OffsetDateTime;
use uuid::Uuid;

use super::DeployError;
use super::row;

pub async fn cancel(
    conn: &mut PgConnection,
    deployment_id: Uuid,
    now: OffsetDateTime,
) -> Result<(), DeployError> {
    if row::cancel(&mut *conn, deployment_id, now).await?.is_some() {
        return Ok(());
    }
    Err(match row::get(&mut *conn, deployment_id).await? {
        Some(_) => DeployError::NotCancellable,
        None => DeployError::NotFound,
    })
}
