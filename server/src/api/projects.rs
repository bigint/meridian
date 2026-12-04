//! Projects: the list, making one, one with its services, renaming one and
//! deleting one.
//!
//! - `GET /api/projects` (listProjects)
//! - `POST /api/projects` (createProject)
//! - `GET /api/projects/{id}` (getProject)
//! - `PATCH /api/projects/{id}` (renameProject)
//! - `DELETE /api/projects/{id}` (deleteProject)

use std::collections::HashMap;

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
    ProjectList, ServiceSummary,
};
use super::services::convert::source_out;
use super::services::{MSG_BAD_NAME, is_unique};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::deployments::Status;
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::service::{Settings, valid_name};
use crate::store;

const MSG_NO_PROJECT: &str = "No such project.";

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(list_projects, create_project))
        .routes(routes!(get_project, rename_project, delete_project))
}

/// Every project, by name
#[utoipa::path(
    get,
    path = "/api/projects",
    operation_id = "listProjects",
    responses(
        (status = 200, description = "The projects.", body = ProjectList),
        (status = 401, description = "Not signed in."),
    )
)]
async fn list_projects(State(state): State<AppState>) -> Result<Json<ProjectList>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    let projects = sqlx::query!(
        r#"SELECT id AS "id!", name, created_at AS "created_at: OffsetDateTime"
           FROM projects ORDER BY name, id"#
    )
    .fetch_all(&mut *conn)
    .await?;
    let counts: HashMap<i64, i64> = sqlx::query!(
        r#"SELECT project_id, COUNT(*) AS "services!: i64" FROM services GROUP BY project_id"#
    )
    .fetch_all(&mut *conn)
    .await?
    .into_iter()
    .map(|c| (c.project_id, c.services))
    .collect();
    // Deployment ids grow, so each project's largest is its newest.
    let mut lasts: HashMap<i64, LastDeploy> = sqlx::query!(
        r#"SELECT deployments.id, deployments.service_id, deployments.status AS "status: Status",
             deployments.created_at AS "created_at: OffsetDateTime",
             services.name AS service_name, services.project_id
           FROM deployments JOIN services ON services.id = deployments.service_id
           WHERE deployments.id IN (
             SELECT MAX(x.id) FROM deployments x JOIN services sx ON sx.id = x.service_id
             GROUP BY sx.project_id)"#
    )
    .fetch_all(&mut *conn)
    .await?
    .into_iter()
    .map(|d| {
        let last = LastDeploy {
            id: d.id,
            service: NamedRef {
                id: d.service_id,
                name: d.service_name,
            },
            status: d.status.into(),
            created_at: d.created_at,
        };
        (d.project_id, last)
    })
    .collect();
    let projects = projects
        .into_iter()
        .map(|p| Project {
            id: p.id,
            name: p.name,
            services_count: counts.get(&p.id).copied().unwrap_or_default(),
            created_at: p.created_at,
            last_deploy: lasts.remove(&p.id),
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
        (status = 401, description = "Not signed in."),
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
    let inserted = sqlx::query_scalar!(
        r#"INSERT INTO projects (name, created_at, updated_at) VALUES ($1, $2, $3)
           RETURNING id AS "id!""#,
        name,
        now,
        now
    )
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
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
    )
)]
async fn get_project(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<ProjectDetail>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    let project = sqlx::query!(
        r#"SELECT id AS "id!", name, created_at AS "created_at: OffsetDateTime"
           FROM projects WHERE id = $1"#,
        id
    )
    .fetch_optional(&mut *conn)
    .await?
    .ok_or_else(|| ApiError::message(StatusCode::NOT_FOUND, MSG_NO_PROJECT))?;
    // Each service's newest deployment and first domain, read only for this
    // project's services.
    let rows = sqlx::query!(
        r#"SELECT services.id AS "id!", services.name, services.settings AS "settings: Stored<Settings>",
             (SELECT d.status FROM deployments d WHERE d.service_id = services.id
               ORDER BY d.id DESC LIMIT 1) AS "status?: Status",
             (SELECT sd.name FROM service_domains sd WHERE sd.service_id = services.id
               ORDER BY sd.id LIMIT 1) AS "domain?: String"
           FROM services WHERE project_id = $1 ORDER BY services.name, services.id"#,
        project.id
    )
    .fetch_all(&mut *conn)
    .await?;
    let mut services = Vec::with_capacity(rows.len());
    for row in rows {
        services.push(ServiceSummary {
            id: row.id,
            name: row.name,
            source: source_out(&row.settings.source).map_err(ApiError::internal)?,
            status: row.status.map(Into::into),
            domain: row.domain,
        });
    }
    Ok(Json(ProjectDetail {
        id: project.id,
        name: project.name,
        created_at: project.created_at,
        services,
    }))
}

/// Rename a project; its services restart with the new name in their variables
#[utoipa::path(
    patch,
    path = "/api/projects/{id}",
    operation_id = "renameProject",
    params(IdParams),
    request_body = ProjectInput,
    responses(
        (status = 204, description = "Renamed."),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
        (status = 422, description = "The form has problems.", body = FormErrors),
    )
)]
async fn rename_project(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<ProjectInput>,
) -> Result<StatusCode, ApiError> {
    let name = input.name.trim();
    if !valid_name(name) {
        return Err(FieldErrors::one("name", MSG_BAD_NAME).into());
    }
    let now = store::now();
    let mut tx = state.store.write().await?;
    let was = sqlx::query_scalar!("SELECT name FROM projects WHERE id = $1 FOR UPDATE", id)
        .fetch_optional(&mut *tx)
        .await?
        .ok_or_else(|| ApiError::message(StatusCode::NOT_FOUND, MSG_NO_PROJECT))?;
    if was == name {
        return Ok(StatusCode::NO_CONTENT);
    }
    let updated = sqlx::query!(
        "UPDATE projects SET name = $1, updated_at = $2 WHERE id = $3",
        name,
        now,
        id
    )
    .execute(&mut *tx)
    .await;
    match updated {
        Ok(_) => {}
        Err(err) if is_unique(&err) => return Err(FieldErrors::one("name", "is taken").into()),
        Err(err) => return Err(err.into()),
    }
    events::record(
        &mut *tx,
        Event {
            action: "project.renamed",
            actor: Some(user.id),
            subject: Some(Subject {
                kind: SubjectType::Project,
                id,
            }),
            details: events::summary(format!("Renamed project {was} to {name}")),
            at: now,
        },
    )
    .await
    .map_err(ApiError::internal)?;
    tx.commit().await?;
    // Every service's desired state carries the project's name.
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Delete a project and its services; their units are removed from the nodes
#[utoipa::path(
    delete,
    path = "/api/projects/{id}",
    operation_id = "deleteProject",
    params(IdParams),
    responses(
        (status = 204, description = "Deleted."),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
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
    // nodes drop the units at their next poll, since nothing places them.
    let name = sqlx::query_scalar!("DELETE FROM projects WHERE id = $1 RETURNING name", id)
        .fetch_optional(&mut *tx)
        .await?
        .ok_or_else(|| ApiError::message(StatusCode::NOT_FOUND, MSG_NO_PROJECT))?;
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
