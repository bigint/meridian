use std::collections::HashMap;
use uuid::Uuid;

use axum::Json;
use axum::Router;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use axum::routing::{get, put};
use sqlx::types::Json as Stored;
use time::OffsetDateTime;

use meridian_proto::node;

use super::model::{
    Created, IdParams, LastDeploy, LatestDeployments, Position, Project, ProjectDetail,
    ProjectInput, ProjectLayoutInput, ProjectLinks, ProjectList, ServiceLink, ServiceSummary,
    VolumeSummary,
};
use super::services::convert::{DeploymentRow, deployment_columns};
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
        .route(
            "/api/projects/{id}/deployments",
            get(get_project_deployments),
        )
        .route(
            "/api/projects/{id}/layout",
            put(put_project_layout).delete(delete_project_layout),
        )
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
            Option<i32>,
            Option<i32>,
        ),
    >(
        "SELECT services.id, services.name, services.settings,
             (SELECT d.status FROM deployments d WHERE d.service_id = services.id
               ORDER BY d.id DESC LIMIT 1) AS status,
             (SELECT sd.name FROM service_domains sd WHERE sd.service_id = services.id
               ORDER BY sd.id LIMIT 1) AS domain,
             p.x, p.y
           FROM services LEFT JOIN service_positions p ON p.service_id = services.id
           WHERE project_id = $1 ORDER BY services.name, services.id",
    )
    .bind(project_id)
    .fetch_all(&mut *conn)
    .await?;
    let ids: Vec<Uuid> = rows.iter().map(|row| row.0).collect();
    let measured = super::services::volume::measured(&mut conn, &ids).await?;
    let mut staged = HashMap::new();
    for svc in service::of_project(&mut *conn, project_id).await? {
        let variables = crate::deployments::pending_variables(&mut conn, &state.vault, &svc)
            .await
            .map_err(ApiError::internal)?;
        staged.insert(svc.id, super::services::service::staged(&svc, variables));
    }
    let mut services = Vec::with_capacity(rows.len());
    for (id, name, settings, status, domain, x, y) in rows {
        services.push(ServiceSummary {
            id,
            name,
            volume: settings.0.volume.clone().map(|v| VolumeSummary {
                path: v.path,
                used_bytes: measured.get(&id).map(|(bytes, _)| *bytes),
            }),
            source: settings.0.source,
            status,
            domain,
            position: x.zip(y).map(|(x, y)| Position { x, y }),
            staged: staged.get(&id).copied().unwrap_or(0),
        });
    }
    Ok(Json(ProjectDetail {
        id: project_id,
        name: project_name,
        created_at,
        services,
    }))
}

/// Each service's newest deployment, in one read rather than one per service
async fn get_project_deployments(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<LatestDeployments>, ApiError> {
    let mut conn = state.store.read().acquire().await?;
    sqlx::query_scalar::<_, Uuid>("SELECT id FROM projects WHERE id = $1")
        .bind(id)
        .fetch_optional(&mut *conn)
        .await?
        .ok_or_else(|| ApiError::not_found("project"))?;
    let rows = sqlx::query_as::<_, DeploymentRow>(concat!(
        "SELECT ",
        deployment_columns!(),
        " FROM services s
           JOIN LATERAL (SELECT * FROM deployments
                          WHERE service_id = s.id ORDER BY id DESC LIMIT 1) d ON true
           LEFT JOIN users u ON u.id = d.actor_id
         WHERE s.project_id = $1"
    ))
    .bind(id)
    .fetch_all(&mut *conn)
    .await?;
    let deployments = rows.into_iter().map(Into::into).collect();
    Ok(Json(LatestDeployments { deployments }))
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

/// Save where cards sit on a project's canvas; services of other projects are skipped
async fn put_project_layout(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<ProjectLayoutInput>,
) -> Result<StatusCode, ApiError> {
    let ids: Vec<Uuid> = input.positions.iter().map(|p| p.service_id).collect();
    let xs: Vec<i32> = input.positions.iter().map(|p| p.x).collect();
    let ys: Vec<i32> = input.positions.iter().map(|p| p.y).collect();
    let mut tx = state.store.write().await?;
    sqlx::query_scalar::<_, Uuid>("SELECT id FROM projects WHERE id = $1")
        .bind(id)
        .fetch_optional(&mut *tx)
        .await?
        .ok_or_else(|| ApiError::not_found("project"))?;
    // The last of a service named twice wins, as one statement can't write a row twice.
    sqlx::query(
        "INSERT INTO service_positions (service_id, x, y)
           SELECT DISTINCT ON (p.service_id) p.service_id, p.x, p.y
             FROM UNNEST($2::uuid[], $3::int[], $4::int[]) WITH ORDINALITY AS p (service_id, x, y, n)
             JOIN services s ON s.id = p.service_id AND s.project_id = $1
            ORDER BY p.service_id, p.n DESC
         ON CONFLICT (service_id) DO UPDATE SET x = EXCLUDED.x, y = EXCLUDED.y",
    )
    .bind(id)
    .bind(&ids)
    .bind(&xs)
    .bind(&ys)
    .execute(&mut *tx)
    .await?;
    tx.commit().await?;
    state.changed([Topic::Project(id)]);
    Ok(StatusCode::NO_CONTENT)
}

/// Forget where cards sit on a project's canvas, so the page lays them all out again
async fn delete_project_layout(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let mut tx = state.store.write().await?;
    sqlx::query_scalar::<_, Uuid>("SELECT id FROM projects WHERE id = $1")
        .bind(id)
        .fetch_optional(&mut *tx)
        .await?
        .ok_or_else(|| ApiError::not_found("project"))?;
    sqlx::query(
        "DELETE FROM service_positions
          WHERE service_id IN (SELECT id FROM services WHERE project_id = $1)",
    )
    .bind(id)
    .execute(&mut *tx)
    .await?;
    tx.commit().await?;
    state.changed([Topic::Project(id)]);
    Ok(StatusCode::NO_CONTENT)
}

/// Rename a project
async fn update_project(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<ProjectInput>,
) -> Result<StatusCode, ApiError> {
    let name = input.name.trim();
    if !valid_name(name) {
        return Err(FieldErrors::one("name", MSG_BAD_NAME).into());
    }
    let mut tx = state.store.write().await?;
    let updated = sqlx::query("UPDATE projects SET name = $1, updated_at = $2 WHERE id = $3")
        .bind(name)
        .bind(store::now())
        .bind(id)
        .execute(&mut *tx)
        .await;
    match updated {
        Ok(done) if done.rows_affected() == 0 => return Err(ApiError::not_found("project")),
        Ok(_) => {}
        Err(err) if is_unique(&err) => return Err(FieldErrors::one("name", "is taken").into()),
        Err(err) => return Err(err.into()),
    }
    tx.commit().await?;
    state.changed([Topic::Project(id), Topic::Projects]);
    Ok(StatusCode::NO_CONTENT)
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
