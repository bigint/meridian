//! A service's deployments, and one deployment's build log.

use axum::Json;
use axum::extract::State;
use time::OffsetDateTime;
use uuid::Uuid;

use super::convert::deployment_with_actor;
use crate::api::model::{self, BuildLog, DeploymentList, ErrorBody, IdParams};
use crate::api::{ApiError, AppState, Path};
use crate::auth::display_name;
use crate::deployments::{self, Kind, Status};
use crate::service;

/// How many deployments a service's list shows.
const LIST_LIMIT: i64 = 50;

/// A deployment as the list reads it, with its actor's name and email
/// address.
#[derive(sqlx::FromRow)]
struct Row {
    id: Uuid,
    service_id: Uuid,
    kind: Kind,
    commit_sha: String,
    commit_message: String,
    repo: String,
    branch: String,
    image: String,
    image_available: bool,
    status: Status,
    error: Option<String>,
    created_at: OffsetDateTime,
    started_at: Option<OffsetDateTime>,
    finished_at: Option<OffsetDateTime>,
    actor_name: Option<String>,
    actor_email: Option<String>,
}

/// The service's last 50 deployments, newest first
#[utoipa::path(
    get,
    path = "/api/services/{id}/deployments",
    operation_id = "listServiceDeployments",
    params(IdParams),
    responses(
        (status = 200, description = "The deployments.", body = DeploymentList),
        (status = 404, description = "No such service.", body = ErrorBody),
    )
)]
pub(super) async fn list_service_deployments(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<DeploymentList>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    if service::get(&mut *conn, id).await?.is_none() {
        return Err(ApiError::not_found("service"));
    }
    let rows = sqlx::query_as::<_, Row>(
        "SELECT deployments.id, service_id, kind, commit_sha, commit_message,
             COALESCE(deployments.settings -> 'source' ->> 'repo', '') AS repo,
             COALESCE(deployments.settings -> 'source' ->> 'branch', '') AS branch,
             image, image <> '' AND image_removed_at IS NULL AS image_available,
             status, error, deployments.created_at, started_at,
             finished_at, users.name AS actor_name, users.email_address AS actor_email
           FROM deployments LEFT JOIN users ON users.id = deployments.actor_id
           WHERE service_id = $1 ORDER BY deployments.id DESC LIMIT $2",
    )
    .bind(id)
    .bind(LIST_LIMIT)
    .fetch_all(&mut *conn)
    .await?;
    let deployments = rows
        .into_iter()
        .map(|r| model::Deployment {
            id: r.id,
            service_id: r.service_id,
            kind: r.kind.into(),
            commit_sha: r.commit_sha,
            commit_message: r.commit_message,
            repo: r.repo,
            branch: r.branch,
            image: r.image,
            image_available: r.image_available,
            status: r.status.into(),
            error: r.error,
            actor: r.actor_email.map(|email| {
                display_name(r.actor_name.as_deref().unwrap_or_default(), &email).to_owned()
            }),
            created_at: r.created_at,
            started_at: r.started_at,
            finished_at: r.finished_at,
        })
        .collect();
    Ok(Json(DeploymentList { deployments }))
}

/// A deployment and its build log, the log's last 1 MiB
#[utoipa::path(
    get,
    path = "/api/deployments/{id}/build-log",
    operation_id = "getBuildLog",
    params(IdParams),
    responses(
        (status = 200, description = "The log.", body = BuildLog),
        (status = 404, description = "No such deployment.", body = ErrorBody),
    )
)]
pub(super) async fn get_build_log(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<BuildLog>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    let (d, log) = deployments::with_build_log(&mut *conn, id)
        .await?
        .ok_or_else(|| ApiError::not_found("deployment"))?;
    Ok(Json(BuildLog {
        log,
        truncated: d.build_log_cut,
        status: d.status.into(),
        deployment: deployment_with_actor(&mut *conn, &d).await?,
        log_days: crate::history::retention(&state.store).await?.event_days,
    }))
}
