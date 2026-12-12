use std::collections::HashMap;

use sqlx::types::Json;
use sqlx::{PgConnection, PgExecutor};
use time::{Duration, OffsetDateTime};
use uuid::Uuid;

use super::Settings;

#[derive(Clone, Debug, sqlx::FromRow)]
pub struct Service {
    pub id: Uuid,
    pub project_id: Uuid,
    pub project_name: String,
    pub name: String,
    pub settings: Json<Settings>,
    pub draft: Option<Json<Settings>>,
    /// `None` is no change.
    pub draft_nodes: Option<Vec<Uuid>>,
    /// For an image service, its image pinned to the digest last seen.
    pub last_head: Option<String>,
    /// Set while a rollback holds pushes back.
    pub auto_deploy_paused_at: Option<OffsetDateTime>,
    pub variables_changed_at: Option<OffsetDateTime>,
}

pub async fn get(db: impl PgExecutor<'_>, id: Uuid) -> Result<Option<Service>, sqlx::Error> {
    sqlx::query_as::<_, Service>(
        "SELECT services.id, project_id, projects.name AS project_name, services.name,
             settings, draft, draft_nodes, last_head, auto_deploy_paused_at, variables_changed_at
           FROM services JOIN projects ON projects.id = services.project_id
           WHERE services.id = $1",
    )
    .bind(id)
    .fetch_optional(db)
    .await
}

/// A project's services, by name
pub async fn of_project(
    db: impl PgExecutor<'_>,
    project_id: Uuid,
) -> Result<Vec<Service>, sqlx::Error> {
    sqlx::query_as::<_, Service>(
        "SELECT services.id, project_id, projects.name AS project_name, services.name,
             settings, draft, draft_nodes, last_head, auto_deploy_paused_at, variables_changed_at
           FROM services JOIN projects ON projects.id = services.project_id
           WHERE project_id = $1 ORDER BY services.name, services.id",
    )
    .bind(project_id)
    .fetch_all(db)
    .await
}

pub async fn auto_deploying(db: impl PgExecutor<'_>) -> Result<Vec<Service>, sqlx::Error> {
    sqlx::query_as::<_, Service>(
        r#"SELECT services.id, project_id, projects.name AS project_name, services.name,
             settings, draft, draft_nodes, last_head, auto_deploy_paused_at, variables_changed_at
           FROM services JOIN projects ON projects.id = services.project_id
           WHERE settings @> '{"auto_deploy": true}'
           ORDER BY services.id"#,
    )
    .fetch_all(db)
    .await
}

/// What a node's unit needs of its service.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct Named {
    pub id: Uuid,
    pub project_id: Uuid,
    pub name: String,
}

pub async fn with_ids(db: impl PgExecutor<'_>, ids: &[Uuid]) -> Result<Vec<Named>, sqlx::Error> {
    sqlx::query_as::<_, Named>(
        "SELECT id, project_id, name FROM services WHERE id = ANY($1) ORDER BY id",
    )
    .bind(ids)
    .fetch_all(db)
    .await
}

/// The first is its public one.
pub async fn domains(
    db: impl PgExecutor<'_>,
    service_id: Uuid,
) -> Result<Vec<String>, sqlx::Error> {
    sqlx::query_scalar::<_, String>(
        "SELECT name FROM service_domains WHERE service_id = $1 ORDER BY id",
    )
    .bind(service_id)
    .fetch_all(db)
    .await
}

/// By service, each list in [`domains`]' order.
pub async fn domains_of(
    db: impl PgExecutor<'_>,
    ids: &[Uuid],
) -> Result<HashMap<Uuid, Vec<String>>, sqlx::Error> {
    let rows = sqlx::query_as::<_, (Uuid, String)>(
        "SELECT service_id, name FROM service_domains WHERE service_id = ANY($1)
           ORDER BY service_id, id",
    )
    .bind(ids)
    .fetch_all(db)
    .await?;
    let mut out: HashMap<Uuid, Vec<String>> = HashMap::new();
    for (service, name) in rows {
        out.entry(service).or_default().push(name);
    }
    Ok(out)
}

pub async fn set_head(
    db: impl PgExecutor<'_>,
    id: Uuid,
    sha: &str,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query("UPDATE services SET last_head = $1, updated_at = $2 WHERE id = $3")
        .bind(sha)
        .bind(now)
        .bind(id)
        .execute(db)
        .await
        .map(drop)
}

pub async fn set_settings(
    db: impl PgExecutor<'_>,
    id: Uuid,
    settings: &Settings,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let settings = Json(settings);
    sqlx::query("UPDATE services SET settings = $1, draft = NULL, updated_at = $2 WHERE id = $3")
        .bind(settings)
        .bind(now)
        .bind(id)
        .execute(db)
        .await
        .map(drop)
}

pub async fn pause_auto_deploy(
    db: impl PgExecutor<'_>,
    id: Uuid,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query("UPDATE services SET auto_deploy_paused_at = $1, updated_at = $2 WHERE id = $3")
        .bind(now)
        .bind(now)
        .bind(id)
        .execute(db)
        .await
        .map(drop)
}

/// Long enough for a node that was down at the delete to hear of it.
pub const DROP_VOLUMES_FOR: Duration = Duration::days(30);

/// Every volume the services' deployments ever mounted is dropped. Call it in the transaction
/// that deletes them, before it does.
pub async fn remember_deleted(
    conn: &mut PgConnection,
    ids: &[Uuid],
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    forget_old_drops(conn, now).await?;
    sqlx::query(
        "INSERT INTO dropped_volumes (volume_id, service_id, dropped_at)
         SELECT DISTINCT (x.settings -> 'volume' ->> 'id')::uuid, x.id, $2 FROM (
             SELECT d.service_id AS id, d.settings FROM deployments d WHERE d.service_id = ANY($1)
             UNION ALL SELECT s.id, s.settings FROM services s WHERE s.id = ANY($1)
           ) x
           WHERE x.settings -> 'volume' ->> 'id' IS NOT NULL
         ON CONFLICT (volume_id) DO NOTHING",
    )
    .bind(ids)
    .bind(now)
    .execute(&mut *conn)
    .await
    .map(drop)
}

/// A volume taken off its service: nodes delete it once nothing mounts it.
pub async fn remember_dropped(
    conn: &mut PgConnection,
    volume: Uuid,
    service: Uuid,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    forget_old_drops(conn, now).await?;
    sqlx::query(
        "INSERT INTO dropped_volumes (volume_id, service_id, dropped_at) VALUES ($1, $2, $3)
         ON CONFLICT (volume_id) DO NOTHING",
    )
    .bind(volume)
    .bind(service)
    .bind(now)
    .execute(&mut *conn)
    .await
    .map(drop)
}

async fn forget_old_drops(conn: &mut PgConnection, now: OffsetDateTime) -> Result<(), sqlx::Error> {
    sqlx::query("DELETE FROM dropped_volumes WHERE dropped_at < $1")
        .bind(now.saturating_sub(DROP_VOLUMES_FOR))
        .execute(conn)
        .await
        .map(drop)
}
