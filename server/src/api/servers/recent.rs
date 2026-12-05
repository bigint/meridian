//! `GET /api/deployments` (listRecentDeployments): the newest deployments
//! across every project, for the fleet's activity.

use axum::Json;
use axum::extract::State;
use time::OffsetDateTime;
use uuid::Uuid;

use crate::api::model::{
    Deployment, FormErrors, ListRecentDeploymentsParams, NamedRef, RecentDeployment,
    RecentDeploymentList,
};
use crate::api::{ApiError, AppState, Query};
use crate::auth::display_name;
use crate::deployments::{Kind, Status};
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

/// A deployment as the list reads it, with its service, project and actor.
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
    service_name: String,
    project_id: Uuid,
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
        "SELECT d.id, d.service_id, d.kind, d.commit_sha, d.commit_message,
             COALESCE(d.settings -> 'source' ->> 'repo', '') AS repo,
             COALESCE(d.settings -> 'source' ->> 'branch', '') AS branch, d.image,
             d.image <> '' AND d.image_removed_at IS NULL AS image_available,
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
            let actor = r.actor_email.as_deref().map(|email| {
                display_name(r.actor_name.as_deref().unwrap_or_default(), email).to_owned()
            });
            RecentDeployment {
                deployment: Deployment {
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
            }
        })
        .collect();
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
