//! A service as the database keeps it, with its project's name, which every
//! page and event that names a service shows beside it.

use sqlx::types::Json;
use sqlx::{PgConnection, PgExecutor};
use time::{Duration, OffsetDateTime};
use uuid::Uuid;

use super::Settings;

/// A row of `services`, with its project's name.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct Service {
    pub id: Uuid,
    pub project_id: Uuid,
    pub project_name: String,
    pub name: String,
    /// What runs.
    pub settings: Json<Settings>,
    /// What the UI changed and hasn't applied yet.
    pub draft: Option<Json<Settings>>,
    /// The node a service with a volume is pinned to (see `placement`).
    /// It is kept after the volume is removed, so the node its data is on
    /// is remembered; a service that never had a volume has none.
    pub server_id: Option<Uuid>,
    /// The branch head Meridian last saw, for a repository service; for an
    /// image service, its image pinned to the digest Meridian last saw its
    /// tag name.
    pub last_head: Option<String>,
    /// Set while a rollback holds pushes back.
    pub auto_deploy_paused_at: Option<OffsetDateTime>,
    /// When the variables last changed, to tell whether a deploy is due.
    pub variables_changed_at: Option<OffsetDateTime>,
}

/// The service with this id.
pub async fn get(db: impl PgExecutor<'_>, id: Uuid) -> Result<Option<Service>, sqlx::Error> {
    sqlx::query_as::<_, Service>(
        "SELECT services.id, project_id, projects.name AS project_name, services.name,
             settings, draft, server_id, last_head, auto_deploy_paused_at, variables_changed_at
           FROM services JOIN projects ON projects.id = services.project_id
           WHERE services.id = $1",
    )
    .bind(id)
    .fetch_optional(db)
    .await
}

/// The services with auto-deploy on, paused or not, in id order: the ones
/// whose branch heads, or images' tags, are polled.
pub async fn auto_deploying(db: impl PgExecutor<'_>) -> Result<Vec<Service>, sqlx::Error> {
    sqlx::query_as::<_, Service>(
        r#"SELECT services.id, project_id, projects.name AS project_name, services.name,
             settings, draft, server_id, last_head, auto_deploy_paused_at, variables_changed_at
           FROM services JOIN projects ON projects.id = services.project_id
           WHERE settings @> '{"auto_deploy": true}'
           ORDER BY services.id"#,
    )
    .fetch_all(db)
    .await
}

/// The services with these ids, in id order.
pub async fn with_ids(db: impl PgExecutor<'_>, ids: &[Uuid]) -> Result<Vec<Service>, sqlx::Error> {
    sqlx::query_as::<_, Service>(
        "SELECT services.id, project_id, projects.name AS project_name, services.name,
             settings, draft, server_id, last_head, auto_deploy_paused_at, variables_changed_at
           FROM services JOIN projects ON projects.id = services.project_id
           WHERE services.id = ANY($1) ORDER BY services.id",
    )
    .bind(ids)
    .fetch_all(db)
    .await
}

/// The service's domains in the order they were added: the first is its
/// public one.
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

/// Records the branch head, or the pinned image, Meridian last saw.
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

/// Makes `settings` what runs, dropping any draft.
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

/// Pauses auto-deploy, so pushes only record the head.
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

/// How long every node is told to delete a deleted service's volume: long
/// enough for a node that was down when it was deleted to hear of it.
const DROP_VOLUMES_FOR: Duration = Duration::days(30);

/// Remembers which of the services `ids`, about to be deleted, have or had
/// a volume (a deployment that has one: being pinned to a node says nothing,
/// a service may run on one node without one), so every node deletes their
/// volumes; and forgets the ones deleted longer ago than
/// [`DROP_VOLUMES_FOR`]. Call it in the transaction that deletes them,
/// before it does.
pub async fn remember_deleted(
    conn: &mut PgConnection,
    ids: &[Uuid],
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query("DELETE FROM deleted_services WHERE deleted_at < $1")
        .bind(now.saturating_sub(DROP_VOLUMES_FOR))
        .execute(&mut *conn)
        .await?;
    sqlx::query(
        "INSERT INTO deleted_services (service_id, deleted_at)
         SELECT s.id, $2 FROM services s
           WHERE s.id = ANY($1)
             AND EXISTS (SELECT 1 FROM deployments d WHERE d.service_id = s.id
                           AND COALESCE(d.settings ->> 'volume_path', '') <> '')
         ON CONFLICT (service_id) DO NOTHING",
    )
    .bind(ids)
    .bind(now)
    .execute(&mut *conn)
    .await
    .map(drop)
}

/// The services deleted in the last [`DROP_VOLUMES_FOR`] that had a volume,
/// in id order: every node deletes their volumes.
pub async fn deleted_with_volume(
    db: impl PgExecutor<'_>,
    now: OffsetDateTime,
) -> Result<Vec<Uuid>, sqlx::Error> {
    sqlx::query_scalar::<_, Uuid>(
        "SELECT service_id FROM deleted_services WHERE deleted_at >= $1 ORDER BY service_id",
    )
    .bind(now.saturating_sub(DROP_VOLUMES_FOR))
    .fetch_all(db)
    .await
}
