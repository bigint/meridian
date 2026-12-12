use axum::extract::State;
use axum::http::StatusCode;

use super::{is_foreign_key, is_unique};
use crate::api::model::{IdParams, ServiceProjectInput};
use crate::api::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::form::FieldErrors;
use crate::live::Topic;
use crate::{service, store};

/// Move a service to another project. Its nodes put its containers on that project's network
/// and answer its private name only there: the project is part of each unit.
pub(super) async fn put_service_project(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<ServiceProjectInput>,
) -> Result<StatusCode, ApiError> {
    let to = input.project_id;
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    if svc.project_id == to {
        return Ok(StatusCode::NO_CONTENT);
    }
    // A build pushes to a path named by the project it was claimed in, and lands at the one the
    // service is in when it ends. Builders claim under the same write lock, so none starts now.
    let building = sqlx::query_scalar::<_, bool>(
        "SELECT EXISTS (SELECT 1 FROM deployments WHERE service_id = $1 AND status = 'building')",
    )
    .bind(id)
    .fetch_one(&mut *tx)
    .await?;
    if building {
        return Err(ApiError::message(
            StatusCode::CONFLICT,
            "A build is running: move the service once it ends.",
        ));
    }
    let moved = sqlx::query("UPDATE services SET project_id = $1, updated_at = $2 WHERE id = $3")
        .bind(to)
        .bind(store::now())
        .bind(id)
        .execute(&mut *tx)
        .await;
    match moved {
        Ok(_) => {}
        Err(err) if is_unique(&err) => {
            return Err(FieldErrors::one(
                "project_id",
                format!("That project has a service named {} already.", svc.name),
            )
            .into());
        }
        Err(err) if is_foreign_key(&err) => return Err(ApiError::not_found("project")),
        Err(err) => return Err(err.into()),
    }
    // Its card would land where it sat in the old project; the new one's page lays it out.
    sqlx::query("DELETE FROM service_positions WHERE service_id = $1")
        .bind(id)
        .execute(&mut *tx)
        .await?;
    tx.commit().await?;
    // The world still files it under the old project until the change feed reaches it.
    let mut topics = state.service_topics(id);
    topics.push(Topic::Project(svc.project_id));
    topics.push(Topic::Project(to));
    state.changed(topics);
    Ok(StatusCode::NO_CONTENT)
}
