use axum::Json;
use axum::extract::State;

use super::convert::{DeploymentRow, deployment, deployment_columns};
use crate::api::model::{BuildLog, DeploymentList, IdParams};
use crate::api::{ApiError, AppState, Path};
use crate::deployments;
use crate::service;

const LIST_LIMIT: i64 = 50;

/// The service's last 50 deployments, newest first
pub(super) async fn list_service_deployments(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<DeploymentList>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    if service::get(&mut *conn, id).await?.is_none() {
        return Err(ApiError::not_found("service"));
    }
    let rows = sqlx::query_as::<_, DeploymentRow>(concat!(
        "SELECT ",
        deployment_columns!(),
        " FROM deployments d LEFT JOIN users u ON u.id = d.actor_id
           WHERE d.service_id = $1 ORDER BY d.id DESC LIMIT $2"
    ))
    .bind(id)
    .bind(LIST_LIMIT)
    .fetch_all(&mut *conn)
    .await?;
    let deployments = rows.into_iter().map(Into::into).collect();
    Ok(Json(DeploymentList { deployments }))
}

/// A deployment and its build log, the log's last 1 MiB
pub(super) async fn get_build_log(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<BuildLog>, ApiError> {
    let not_found = || ApiError::not_found("deployment");
    let mut conn = state.store.read().acquire().await?;
    let (d, log) = deployments::with_build_log(&mut conn, id)
        .await?
        .ok_or_else(not_found)?;
    Ok(Json(BuildLog {
        log,
        truncated: d.build_log_cut,
        deployment: deployment(&mut *conn, d.id).await?.ok_or_else(not_found)?,
        log_days: crate::history::retention(&state.store).await?.event_days,
    }))
}
