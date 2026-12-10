use std::collections::HashMap;
use uuid::Uuid;

use axum::Json;
use axum::Router;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use axum::routing::get;
use sqlx::types::Json as Stored;
use time::OffsetDateTime;

use meridian_proto::node;

use super::model::{
    Created, IdParams, LastDeploy, Project, ProjectDetail, ProjectInput, ProjectLinks, ProjectList,
    ProjectUpdate, ServiceLink, ServiceSummary, VolumeSummary,
};
use super::services::{MSG_BAD_NAME, is_unique};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::deployments::Status;
use crate::form::FieldErrors;
use crate::live::Topic;
use crate::service::{self, Settings, valid_name};
use crate::store;

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/projects", get(list_projects).post(create_project))
        .route(
            "/api/projects/{id}",
            get(get_project)
                .patch(update_project)
                .delete(delete_project),
        )
        .route("/api/projects/{id}/links", get(get_project_links))
}

/// Every project, by name
async fn list_projects(State(state): State<AppState>) -> Result<Json<ProjectList>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    let projects =
        sqlx::query_as::<_, (Uuid, String)>("SELECT id, name FROM projects ORDER BY name, id")
            .fetch_all(&mut *conn)
            .await?;
    let counts: HashMap<Uuid, i64> = sqlx::query_as::<_, (Uuid, i64)>(
        "SELECT project_id, COUNT(*) AS services FROM services GROUP BY project_id",
    )
    .fetch_all(&mut *conn)
    .await?
    .into_iter()
    .collect();
    // Deployment ids grow, so each project's largest is its newest: each service's newest, then the project's.
    let mut lasts: HashMap<Uuid, LastDeploy> =
        sqlx::query_as::<_, (Uuid, Status, OffsetDateTime, String, Uuid)>(
            "SELECT DISTINCT ON (s.project_id) d.id, d.status, d.created_at,
                 s.name AS service_name, s.project_id
               FROM services s CROSS JOIN LATERAL (
                 SELECT id, status, created_at FROM deployments
                 WHERE service_id = s.id ORDER BY id DESC LIMIT 1
               ) d
               ORDER BY s.project_id, d.id DESC",
        )
        .fetch_all(&mut *conn)
        .await?
        .into_iter()
        .map(|(id, status, created_at, service_name, project_id)| {
            let last = LastDeploy {
                id,
                service_name,
                status,
                created_at,
            };
            (project_id, last)
        })
        .collect();
    let projects = projects
        .into_iter()
        .map(|(id, name)| Project {
            id,
            name,
            services_count: counts.get(&id).copied().unwrap_or_default(),
            last_deploy: lasts.remove(&id),
        })
        .collect();
    Ok(Json(ProjectList { projects }))
}

/// Make a project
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
    state.changed([Topic::Project(id), Topic::Projects]);
    Ok((StatusCode::CREATED, Json(Created { id })).into_response())
}

/// A project and its services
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
    let ids: Vec<Uuid> = rows.iter().map(|row| row.0).collect();
    let measured = super::services::volume::measured(&mut conn, &ids).await?;
    let mut services = Vec::with_capacity(rows.len());
    for (id, name, settings, status, domain) in rows {
        services.push(ServiceSummary {
            id,
            name,
            volume: settings.0.volume_path.clone().map(|path| VolumeSummary {
                path,
                used_bytes: measured.get(&id).map(|(bytes, _)| *bytes),
            }),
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
    let sealed = sqlx::query_as::<_, (Uuid, String, Vec<u8>)>(
        "SELECT v.service_id, v.name, v.value FROM variables v
           JOIN services s ON s.id = v.service_id
         WHERE s.project_id = $1",
    )
    .bind(id)
    .fetch_all(&mut *conn)
    .await?;
    let mut opened: HashMap<Uuid, Vec<String>> = HashMap::new();
    for (service_id, name, value) in sealed {
        let value = service::open_variable(&state.vault, service_id, &name, &value)
            .map_err(ApiError::internal)?;
        opened
            .entry(service_id)
            .or_default()
            .push(value.to_lowercase());
    }
    let mut links = Vec::new();
    for (from, _) in &services {
        let values = opened.get(from).map_or(&[][..], Vec::as_slice);
        for (to, host) in &hosts {
            if to != from && values.iter().any(|value| names_host(value, host)) {
                links.push(ServiceLink {
                    from: *from,
                    to: *to,
                });
            }
        }
    }
    Ok(Json(ProjectLinks { links }))
}

/// Whole: `my-api.meridian.internal` doesn't name `api.meridian.internal`.
fn names_host(value: &str, host: &str) -> bool {
    value.match_indices(host).any(|(at, _)| {
        let before = value[..at].chars().next_back();
        let after = value[at + host.len()..].chars().next();
        let part = |c: char| c.is_ascii_alphanumeric() || c == '-' || c == '.';
        !before.is_some_and(part) && !after.is_some_and(|c| c.is_ascii_alphanumeric() || c == '-')
    })
}

/// Rename a project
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
    state.changed([Topic::Project(id), Topic::Projects]);
    Ok(StatusCode::NO_CONTENT)
}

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
async fn delete_project(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    // Nodes drop the units and volumes at their next poll, since nothing places them.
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
    state.changed([Topic::Project(id), Topic::Projects]);
    Ok(StatusCode::NO_CONTENT)
}
