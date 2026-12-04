//! Projects: the list, making one, one with its services, renaming one or
//! setting the nodes it may use, and deleting one.
//!
//! - `GET /api/projects` (listProjects)
//! - `POST /api/projects` (createProject)
//! - `GET /api/projects/{id}` (getProject)
//! - `PATCH /api/projects/{id}` (updateProject)
//! - `DELETE /api/projects/{id}` (deleteProject)

use std::collections::{HashMap, HashSet};

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use sqlx::types::Json as Stored;
use time::OffsetDateTime;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{
    ErrorBody, FormErrors, IdParams, LastDeploy, NamedRef, Project, ProjectDetail, ProjectInput,
    ProjectList, ProjectUpdate, ServiceSummary,
};
use super::services::convert::source_out;
use super::services::{MSG_BAD_NAME, is_unique};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::deployments::Status;
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::placement;
use crate::service::{self, Settings, valid_name};
use crate::{servers, store};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(list_projects, create_project))
        .routes(routes!(get_project, update_project, delete_project))
}

/// Every project, by name
#[utoipa::path(
    get,
    path = "/api/projects",
    operation_id = "listProjects",
    responses(
        (status = 200, description = "The projects.", body = ProjectList),
    )
)]
async fn list_projects(State(state): State<AppState>) -> Result<Json<ProjectList>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    let projects = sqlx::query_as::<_, (i64, String, OffsetDateTime)>(
        "SELECT id, name, created_at FROM projects ORDER BY name, id",
    )
    .fetch_all(&mut *conn)
    .await?;
    let counts: HashMap<i64, i64> = sqlx::query_as::<_, (i64, i64)>(
        "SELECT project_id, COUNT(*) AS services FROM services GROUP BY project_id",
    )
    .fetch_all(&mut *conn)
    .await?
    .into_iter()
    .collect();
    // Deployment ids grow, so each project's largest is its newest.
    let mut lasts: HashMap<i64, LastDeploy> =
        sqlx::query_as::<_, (i64, i64, Status, OffsetDateTime, String, i64)>(
            "SELECT deployments.id, deployments.service_id, deployments.status,
                 deployments.created_at, services.name AS service_name, services.project_id
               FROM deployments JOIN services ON services.id = deployments.service_id
               WHERE deployments.id IN (
                 SELECT MAX(x.id) FROM deployments x JOIN services sx ON sx.id = x.service_id
                 GROUP BY sx.project_id)",
        )
        .fetch_all(&mut *conn)
        .await?
        .into_iter()
        .map(
            |(id, service_id, status, created_at, service_name, project_id)| {
                let last = LastDeploy {
                    id,
                    service: NamedRef {
                        id: service_id,
                        name: service_name,
                    },
                    status: status.into(),
                    created_at,
                };
                (project_id, last)
            },
        )
        .collect();
    let projects = projects
        .into_iter()
        .map(|(id, name, created_at)| Project {
            id,
            name,
            services_count: counts.get(&id).copied().unwrap_or_default(),
            created_at,
            last_deploy: lasts.remove(&id),
        })
        .collect();
    Ok(Json(ProjectList { projects }))
}

/// Make a project
#[utoipa::path(
    post,
    path = "/api/projects",
    operation_id = "createProject",
    request_body = ProjectInput,
    responses(
        (status = 201, description = "Made.", body = Project),
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
async fn create_project(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    JsonBody(input): JsonBody<ProjectInput>,
) -> Result<Response, ApiError> {
    let name = input.name.trim();
    if !valid_name(name) {
        return Err(FieldErrors::one("name", MSG_BAD_NAME).into());
    }
    let now = store::now();
    let mut tx = state.store.write().await?;
    let inserted = sqlx::query_scalar::<_, i64>(
        "INSERT INTO projects (name, created_at, updated_at) VALUES ($1, $2, $3) RETURNING id",
    )
    .bind(name)
    .bind(now)
    .bind(now)
    .fetch_one(&mut *tx)
    .await;
    let id = match inserted {
        Ok(id) => id,
        Err(err) if is_unique(&err) => return Err(FieldErrors::one("name", "is taken").into()),
        Err(err) => return Err(err.into()),
    };
    events::record(
        &mut *tx,
        Event {
            action: "project.created",
            actor: Some(user.id),
            subject: Some(Subject {
                kind: SubjectType::Project,
                id,
            }),
            details: events::summary(format!("Made project {name}")),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    state.changed();
    let project = Project {
        id,
        name: name.to_owned(),
        services_count: 0,
        created_at: now,
        last_deploy: None,
    };
    Ok((StatusCode::CREATED, Json(project)).into_response())
}

/// A project and its services
#[utoipa::path(
    get,
    path = "/api/projects/{id}",
    operation_id = "getProject",
    params(IdParams),
    responses(
        (status = 200, description = "The project.", body = ProjectDetail),
        (status = 404, description = "No such project.", body = ErrorBody),
    )
)]
async fn get_project(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<ProjectDetail>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    let (project_id, project_name, created_at) =
        sqlx::query_as::<_, (i64, String, OffsetDateTime)>(
            "SELECT id, name, created_at FROM projects WHERE id = $1",
        )
        .bind(id)
        .fetch_optional(&mut *conn)
        .await?
        .ok_or_else(|| ApiError::not_found("project"))?;
    // Each service's newest deployment and first domain, read only for this
    // project's services.
    let rows = sqlx::query_as::<
        _,
        (
            i64,
            String,
            Stored<Settings>,
            Option<Status>,
            Option<String>,
        ),
    >(
        "SELECT services.id, services.name, services.settings,
             (SELECT d.status FROM deployments d WHERE d.service_id = services.id
               ORDER BY d.id DESC LIMIT 1) AS status,
             (SELECT sd.name FROM service_domains sd WHERE sd.service_id = services.id
               ORDER BY sd.id LIMIT 1) AS domain
           FROM services WHERE project_id = $1 ORDER BY services.name, services.id",
    )
    .bind(project_id)
    .fetch_all(&mut *conn)
    .await?;
    let node_ids = node_ids(&mut conn, project_id).await?;
    let mut services = Vec::with_capacity(rows.len());
    for (id, name, settings, status, domain) in rows {
        services.push(ServiceSummary {
            id,
            name,
            source: source_out(&settings.source).map_err(ApiError::internal)?,
            status: status.map(Into::into),
            domain,
        });
    }
    Ok(Json(ProjectDetail {
        id: project_id,
        name: project_name,
        created_at,
        node_ids,
        services,
    }))
}

/// The nodes a project names, by server id, in id order.
async fn node_ids(conn: &mut sqlx::PgConnection, project_id: i64) -> Result<Vec<i64>, sqlx::Error> {
    sqlx::query_scalar::<_, i64>(
        "SELECT server_id FROM project_nodes WHERE project_id = $1 ORDER BY server_id",
    )
    .bind(project_id)
    .fetch_all(conn)
    .await
}

/// Rename a project, or set the nodes it may use
///
/// A new name restarts its services with it in their variables. New nodes
/// move its services: every service without a volume runs on each of them,
/// and one with a volume moves to one of them when its node is no longer
/// among them.
#[utoipa::path(
    patch,
    path = "/api/projects/{id}",
    operation_id = "updateProject",
    params(IdParams),
    request_body = ProjectUpdate,
    responses(
        (status = 204, description = "Saved."),
        (status = 404, description = "No such project.", body = ErrorBody),
        (status = 422, description = "The form has problems, by field: name or node_ids.", body = FormErrors),
    )
)]
async fn update_project(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<ProjectUpdate>,
) -> Result<StatusCode, ApiError> {
    let name = input.name.as_deref().map(str::trim);
    if name.is_some_and(|name| !valid_name(name)) {
        return Err(FieldErrors::one("name", MSG_BAD_NAME).into());
    }
    let now = store::now();
    let mut tx = state.store.write().await?;
    let was = sqlx::query_scalar::<_, String>("SELECT name FROM projects WHERE id = $1 FOR UPDATE")
        .bind(id)
        .fetch_optional(&mut *tx)
        .await?
        .ok_or_else(|| ApiError::not_found("project"))?;
    let mut changed = false;
    if let Some(name) = name.filter(|name| *name != was) {
        rename(&mut tx, user.id, id, &was, name, now).await?;
        changed = true;
    }
    if let Some(mut ids) = input.node_ids {
        ids.sort_unstable();
        ids.dedup();
        let nodes = servers::live_nodes(&mut *tx).await?;
        let live: HashSet<i64> = nodes.iter().map(|n| n.id).collect();
        if ids.iter().any(|id| !live.contains(id)) {
            return Err(FieldErrors::one("node_ids", "Pick nodes that are still there.").into());
        }
        if node_ids(&mut tx, id).await? != ids {
            sqlx::query("DELETE FROM project_nodes WHERE project_id = $1")
                .bind(id)
                .execute(&mut *tx)
                .await?;
            sqlx::query(
                "INSERT INTO project_nodes (project_id, server_id)
                 SELECT $1, unnest($2::bigint[])",
            )
            .bind(id)
            .bind(&ids)
            .execute(&mut *tx)
            .await?;
            let project = name.unwrap_or(&was);
            let summary = if ids.is_empty() {
                format!("Project {project} now runs on every node")
            } else {
                let names: Vec<&str> = nodes
                    .iter()
                    .filter(|n| ids.contains(&n.id))
                    .map(|n| n.name.as_str())
                    .collect();
                format!("Project {project} now runs on {}", names.join(", "))
            };
            events::record(
                &mut *tx,
                Event {
                    action: "project.nodes_changed",
                    actor: Some(user.id),
                    subject: Some(Subject {
                        kind: SubjectType::Project,
                        id,
                    }),
                    details: events::summary(summary),
                    at: now,
                },
            )
            .await
            .map_err(ApiError::internal)?;
            // Services with a volume on a node it may no longer use move.
            placement::repin_tx(&mut tx, now)
                .await
                .map_err(ApiError::internal)?;
            changed = true;
        }
    }
    if !changed {
        return Ok(StatusCode::NO_CONTENT);
    }
    tx.commit().await?;
    // Every service's desired state carries the project's name, and its
    // nodes decide where they run.
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Renames project `id` from `was` to `name`, and records it.
async fn rename(
    tx: &mut store::Tx,
    actor: i64,
    id: i64,
    was: &str,
    name: &str,
    now: OffsetDateTime,
) -> Result<(), ApiError> {
    let updated = sqlx::query("UPDATE projects SET name = $1, updated_at = $2 WHERE id = $3")
        .bind(name)
        .bind(now)
        .bind(id)
        .execute(&mut **tx)
        .await;
    match updated {
        Ok(_) => {}
        Err(err) if is_unique(&err) => return Err(FieldErrors::one("name", "is taken").into()),
        Err(err) => return Err(err.into()),
    }
    events::record(
        &mut **tx,
        Event {
            action: "project.renamed",
            actor: Some(actor),
            subject: Some(Subject {
                kind: SubjectType::Project,
                id,
            }),
            details: events::summary(format!("Renamed project {was} to {name}")),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)
}

/// Delete a project and its services; their units are removed from the nodes
#[utoipa::path(
    delete,
    path = "/api/projects/{id}",
    operation_id = "deleteProject",
    params(IdParams),
    responses(
        (status = 204, description = "Deleted."),
        (status = 404, description = "No such project.", body = ErrorBody),
    )
)]
async fn delete_project(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    // The services, their variables and deployments go with the project;
    // nodes drop the units at their next poll, since nothing places them,
    // and the services' volumes.
    let services = sqlx::query_scalar::<_, i64>("SELECT id FROM services WHERE project_id = $1")
        .bind(id)
        .fetch_all(&mut *tx)
        .await?;
    service::remember_deleted(&mut tx, &services, now).await?;
    let name = sqlx::query_scalar::<_, String>("DELETE FROM projects WHERE id = $1 RETURNING name")
        .bind(id)
        .fetch_optional(&mut *tx)
        .await?
        .ok_or_else(|| ApiError::not_found("project"))?;
    events::record(
        &mut *tx,
        Event {
            action: "project.deleted",
            actor: Some(user.id),
            subject: Some(Subject {
                kind: SubjectType::Project,
                id,
            }),
            details: events::summary(format!("Deleted project {name}")),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}
