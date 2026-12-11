use axum::Json;
use axum::extract::State;
use uuid::Uuid;

use crate::api::model::{
    self, ListRecentDeploymentsParams, NamedRef, RecentDeployment, RecentDeploymentList,
};
use crate::api::services::convert::{DeploymentRow, deployment_columns};
use crate::api::{ApiError, AppState, Query};
use crate::deployments::Status;
use crate::form::FieldErrors;

const DEFAULT_LIMIT: i64 = 20;

#[derive(sqlx::FromRow)]
struct Row {
    #[sqlx(flatten)]
    deployment: DeploymentRow,
    service_name: String,
    project_id: Uuid,
    project_name: String,
}

/// The newest deployments fleet-wide, with their service and project
pub(super) async fn list_recent_deployments(
    State(state): State<AppState>,
    Query(params): Query<ListRecentDeploymentsParams>,
) -> Result<Json<RecentDeploymentList>, ApiError> {
    let statuses = statuses(&params.status)?;
    let limit = match params.limit.unwrap_or_default() {
        0 => DEFAULT_LIMIT,
        n if n > 0 => n,
        _ => return Err(FieldErrors::one("limit", "must be 1 or more").into()),
    };
    let rows = sqlx::query_as::<_, Row>(concat!(
        "SELECT ",
        deployment_columns!(),
        ", s.name AS service_name, p.id AS project_id, p.name AS project_name
           FROM deployments d
           JOIN services s ON s.id = d.service_id
           JOIN projects p ON p.id = s.project_id
           LEFT JOIN users u ON u.id = d.actor_id
           WHERE d.status = ANY($1)
           ORDER BY d.id DESC LIMIT $2"
    ))
    .bind(statuses.iter().map(|s| s.as_str()).collect::<Vec<_>>())
    .bind(limit)
    .fetch_all(state.store.read())
    .await?;

    let deployments = rows
        .into_iter()
        .map(|r| {
            let d = model::Deployment::from(r.deployment);
            RecentDeployment {
                id: d.id,
                kind: d.kind,
                commit_sha: d.commit_sha,
                commit_message: d.commit_message,
                image: d.image,
                status: d.status,
                error: d.error,
                actor: d.actor,
                actor_email: d.actor_email,
                created_at: d.created_at,
                started_at: d.started_at,
                finished_at: d.finished_at,
                service: NamedRef {
                    id: d.service_id,
                    name: r.service_name,
                },
                project: NamedRef {
                    id: r.project_id,
                    name: r.project_name,
                },
            }
        })
        .collect();
    Ok(Json(RecentDeploymentList { deployments }))
}

/// Every status when blank.
fn statuses(raw: &str) -> Result<Vec<Status>, FieldErrors> {
    let raw = raw.trim();
    if raw.is_empty() {
        return Ok(Status::ALL.to_vec());
    }
    raw.split(',')
        .map(str::trim)
        .map(|status| {
            Status::parse(status)
                .ok_or_else(|| FieldErrors::one("status", format!("{status:?} isn't a status")))
        })
        .collect()
}
