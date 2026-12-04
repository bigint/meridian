//! `GET /api/deployments` (listRecentDeployments): the newest deployments
//! across every project, for the fleet's activity.

use axum::Json;
use axum::extract::State;
use time::OffsetDateTime;

use crate::api::model::{
    Deployment, DeploymentKind, DeploymentStatus, FormErrors, ListRecentDeploymentsParams,
    NamedRef, RecentDeployment, RecentDeploymentList,
};
use crate::api::{ApiError, AppState, Query};
use crate::form::FieldErrors;

/// Every status a deployment moves through, which the filter may name.
const STATUSES: [&str; 7] = [
    "queued",
    "building",
    "deploying",
    "active",
    "failed",
    "cancelled",
    "removed",
];
const DEFAULT_LIMIT: i64 = 20;
const MAX_LIMIT: i64 = 100;

/// A row the database holds that the contract has no word for. The schema's
/// checks keep it from happening.
#[derive(Debug, thiserror::Error)]
#[error("deployment {id} has an unknown {what} {value:?}")]
struct UnknownWord {
    id: i64,
    what: &'static str,
    value: String,
}

/// A deployment as the list reads it, with its service, project and actor.
#[derive(sqlx::FromRow)]
struct Row {
    id: i64,
    service_id: i64,
    actor_id: Option<i64>,
    kind: String,
    commit_sha: String,
    commit_message: String,
    image: String,
    status: String,
    error: Option<String>,
    created_at: OffsetDateTime,
    started_at: Option<OffsetDateTime>,
    finished_at: Option<OffsetDateTime>,
    service_name: String,
    project_id: i64,
    project_name: String,
    actor_name: Option<String>,
    actor_email: Option<String>,
}

/// The newest deployments fleet-wide, with their service and project
#[utoipa::path(
    get,
    path = "/api/deployments",
    operation_id = "listRecentDeployments",
    params(ListRecentDeploymentsParams),
    responses(
        (status = 200, description = "The deployments, newest first.", body = RecentDeploymentList),
        (status = 401, description = "Not signed in."),
        (status = 422, description = "A parameter is wrong.", body = FormErrors),
    )
)]
pub(super) async fn list_recent_deployments(
    State(state): State<AppState>,
    Query(params): Query<ListRecentDeploymentsParams>,
) -> Result<Json<RecentDeploymentList>, ApiError> {
    let statuses = statuses(&params.status)?;
    let limit = match params.limit.unwrap_or_default() {
        0 => DEFAULT_LIMIT,
        n if (1..=MAX_LIMIT).contains(&n) => n,
        _ => {
            return Err(FieldErrors::one("limit", format!("must be 1–{MAX_LIMIT}")).into());
        }
    };
    let rows = sqlx::query_as::<_, Row>(
        "SELECT d.id, d.service_id, d.actor_id, d.kind, d.commit_sha, d.commit_message, d.image,
             d.status, d.error, d.created_at, d.started_at, d.finished_at,
             s.name AS service_name, p.id AS project_id, p.name AS project_name,
             u.name AS actor_name, u.email_address AS actor_email
           FROM deployments d
           JOIN services s ON s.id = d.service_id
           JOIN projects p ON p.id = s.project_id
           LEFT JOIN users u ON u.id = d.actor_id
           WHERE d.status = ANY($1)
           ORDER BY d.id DESC LIMIT $2",
    )
    .bind(&statuses[..])
    .bind(limit)
    .fetch_all(state.store.read())
    .await?;

    let deployments = rows
        .into_iter()
        .map(|r| {
            let unknown = |what, value: &str| UnknownWord {
                id: r.id,
                what,
                value: value.to_owned(),
            };
            let kind = kind(&r.kind).ok_or_else(|| unknown("kind", &r.kind))?;
            let status = status(&r.status).ok_or_else(|| unknown("status", &r.status))?;
            // The actor's name, or their email address when it is blank.
            let actor = r.actor_id.map(|_| match r.actor_name {
                Some(name) if !name.trim().is_empty() => name,
                _ => r.actor_email.unwrap_or_default(),
            });
            Ok(RecentDeployment {
                deployment: Deployment {
                    id: r.id,
                    service_id: r.service_id,
                    kind,
                    commit_sha: r.commit_sha,
                    commit_message: r.commit_message,
                    image: r.image,
                    status,
                    error: r.error,
                    actor,
                    created_at: r.created_at,
                    started_at: r.started_at,
                    finished_at: r.finished_at,
                },
                service: NamedRef {
                    id: r.service_id,
                    name: r.service_name,
                },
                project: NamedRef {
                    id: r.project_id,
                    name: r.project_name,
                },
            })
        })
        .collect::<Result<_, UnknownWord>>()
        .map_err(ApiError::internal)?;
    Ok(Json(RecentDeploymentList { deployments }))
}

/// The statuses a comma list names, each checked; every status when it is
/// blank.
fn statuses(raw: &str) -> Result<Vec<&str>, FieldErrors> {
    let raw = raw.trim();
    if raw.is_empty() {
        return Ok(STATUSES.to_vec());
    }
    raw.split(',')
        .map(str::trim)
        .map(|status| {
            STATUSES
                .into_iter()
                .find(|s| *s == status)
                .ok_or_else(|| FieldErrors::one("status", format!("{status:?} isn't a status")))
        })
        .collect()
}

fn kind(word: &str) -> Option<DeploymentKind> {
    Some(match word {
        "push" => DeploymentKind::Push,
        "manual" => DeploymentKind::Manual,
        "rollback" => DeploymentKind::Rollback,
        "redeploy" => DeploymentKind::Redeploy,
        _ => return None,
    })
}

fn status(word: &str) -> Option<DeploymentStatus> {
    Some(match word {
        "queued" => DeploymentStatus::Queued,
        "building" => DeploymentStatus::Building,
        "deploying" => DeploymentStatus::Deploying,
        "active" => DeploymentStatus::Active,
        "failed" => DeploymentStatus::Failed,
        "cancelled" => DeploymentStatus::Cancelled,
        "removed" => DeploymentStatus::Removed,
        _ => return None,
    })
}
