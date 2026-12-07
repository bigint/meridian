use sqlx::PgConnection;
use time::OffsetDateTime;
use uuid::Uuid;

use super::DeployError;
use super::row::{self, Deployment};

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
