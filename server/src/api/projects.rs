//! Projects: the list, making one, one with its services, which of its
//! services reach which, renaming one, and deleting one.

use std::collections::HashMap;
use uuid::Uuid;

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use sqlx::types::Json as Stored;
use time::OffsetDateTime;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use meridian_proto::node;

use super::model::{
    IdParams, LastDeploy, NamedRef, Project, ProjectDetail, ProjectInput, ProjectLinks,
    ProjectList, ProjectUpdate, ServiceLink, ServiceSummary,
};
use super::services::{MSG_BAD_NAME, is_unique};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::deployments::{self, Status};
use crate::form::FieldErrors;
use crate::service::{self, Settings, valid_name};
use crate::store;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(list_projects, create_project))
        .routes(routes!(get_project, update_project, delete_project))
        .routes(routes!(get_project_links))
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
    let projects = sqlx::query_as::<_, (Uuid, String, OffsetDateTime)>(
        "SELECT id, name, created_at FROM projects ORDER BY name, id",
    )
    .fetch_all(&mut *conn)
    .await?;
    let counts: HashMap<Uuid, i64> = sqlx::query_as::<_, (Uuid, i64)>(
        "SELECT project_id, COUNT(*) AS services FROM services GROUP BY project_id",
    )
    .fetch_all(&mut *conn)
    .await?
    .into_iter()
    .collect();
    // Deployment ids grow, so each project's largest is its newest.
    let mut lasts: HashMap<Uuid, LastDeploy> =
        sqlx::query_as::<_, (Uuid, Uuid, Status, OffsetDateTime, String, Uuid)>(
            "SELECT DISTINCT ON (services.project_id) deployments.id, deployments.service_id,
                 deployments.status, deployments.created_at, services.name AS service_name,
                 services.project_id
               FROM deployments JOIN services ON services.id = deployments.service_id
               ORDER BY services.project_id, deployments.id DESC",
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
                    status,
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
    )
)]
async fn create_project(
    State(state): State<AppState>,
    _: SignedIn,
    JsonBody(input): JsonBody<ProjectInput>,
) -> Result<Response, ApiError> {
    let name = input.name.trim();
    if !valid_name(name) {
        return Err(FieldErrors::one("name", MSG_BAD_NAME).into());
    }
    let now = store::now();
    let mut tx = state.store.write().await?;
    let inserted = sqlx::query_scalar::<_, Uuid>(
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
    )
)]
async fn get_project(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<ProjectDetail>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    let (project_id, project_name, created_at) =
        sqlx::query_as::<_, (Uuid, String, OffsetDateTime)>(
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
            Uuid,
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
    let mut services = Vec::with_capacity(rows.len());
    for (id, name, settings, status, domain) in rows {
        services.push(ServiceSummary {
            id,
            name,
            port: settings.0.port,
            volume: settings.0.volume_path.is_some(),
            source: settings.0.source,
            status,
            domain,
        });
    }
    Ok(Json(ProjectDetail {
        id: project_id,
        name: project_name,
        created_at,
        services,
    }))
}

/// Which of a project's services reach which
///
/// A link is a service's variable whose value names another service of the
/// project at its private name, `<service>.meridian.internal`. Only the
/// variables' names are answered, never their values.
#[utoipa::path(
    get,
    path = "/api/projects/{id}/links",
    operation_id = "getProjectLinks",
    params(IdParams),
    responses(
        (status = 200, description = "The links.", body = ProjectLinks),
    )
)]
async fn get_project_links(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<ProjectLinks>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    sqlx::query_scalar::<_, Uuid>("SELECT id FROM projects WHERE id = $1")
        .bind(id)
        .fetch_optional(&mut *conn)
        .await?
        .ok_or_else(|| ApiError::not_found("project"))?;
    let services = sqlx::query_as::<_, (Uuid, String)>(
        "SELECT id, name FROM services WHERE project_id = $1 ORDER BY name, id",
    )
    .bind(id)
    .fetch_all(&mut *conn)
    .await?;
    let hosts: Vec<(Uuid, String)> = services
        .iter()
        .map(|(id, name)| (*id, node::private_domain(name).to_lowercase()))
        .collect();
    let mut links = Vec::new();
    for (from, _) in &services {
        let vars = deployments::variables(&mut conn, &state.vault, *from)
            .await
            .map_err(ApiError::internal)?;
        let values: Vec<(&String, String)> = vars
            .iter()
            .map(|(name, value)| (name, value.to_lowercase()))
            .collect();
        for (to, host) in &hosts {
            if to == from {
                continue;
            }
            let variables: Vec<String> = values
                .iter()
                .filter(|(_, value)| names_host(value, host))
                .map(|(name, _)| (*name).clone())
                .collect();
            if !variables.is_empty() {
                links.push(ServiceLink {
                    from: *from,
                    to: *to,
                    variables,
                });
            }
        }
    }
    Ok(Json(ProjectLinks { links }))
}

/// Whether `value` names `host` whole: not as the end of a longer name, as
/// `my-api.meridian.internal` ends with `api.meridian.internal`.
fn names_host(value: &str, host: &str) -> bool {
    value.match_indices(host).any(|(at, _)| {
        let before = value[..at].chars().next_back();
        let after = value[at + host.len()..].chars().next();
        let part = |c: char| c.is_ascii_alphanumeric() || c == '-' || c == '.';
        !before.is_some_and(part) && !after.is_some_and(|c| c.is_ascii_alphanumeric() || c == '-')
    })
}

/// Rename a project
///
/// A new name restarts its services with it in their variables.
#[utoipa::path(
    patch,
    path = "/api/projects/{id}",
    operation_id = "updateProject",
    params(IdParams),
    request_body = ProjectUpdate,
    responses(
        (status = 204, description = "Saved."),
    )
)]
async fn update_project(
    State(state): State<AppState>,
    _: SignedIn,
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
    let Some(name) = name.filter(|name| *name != was) else {
        return Ok(StatusCode::NO_CONTENT);
    };
    rename(&mut tx, id, name, now).await?;
    tx.commit().await?;
    // Every service's desired state carries the project's name.
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Renames project `id` to `name`.
async fn rename(
    tx: &mut store::Tx,
    id: Uuid,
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
    Ok(())
}

/// Delete a project and its services; their units are removed from the nodes
#[utoipa::path(
    delete,
    path = "/api/projects/{id}",
    operation_id = "deleteProject",
    params(IdParams),
    responses(
        (status = 204, description = "Deleted."),
    )
)]
async fn delete_project(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    // The services, their variables and deployments go with the project;
    // nodes drop the units at their next poll, since nothing places them,
    // and the services' volumes.
    let services = sqlx::query_scalar::<_, Uuid>("SELECT id FROM services WHERE project_id = $1")
        .bind(id)
        .fetch_all(&mut *tx)
        .await?;
    service::remember_deleted(&mut tx, &services, now).await?;
    sqlx::query_scalar::<_, Uuid>("DELETE FROM projects WHERE id = $1 RETURNING id")
        .bind(id)
        .fetch_optional(&mut *tx)
        .await?
        .ok_or_else(|| ApiError::not_found("project"))?;
    tx.commit().await?;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}
