//! A service as the database keeps it, with its project's name, which every
//! page and event that names a service shows beside it.

use sqlx::PgExecutor;
use sqlx::types::Json;
use time::OffsetDateTime;

use super::Settings;

/// A row of `services`, with its project's name.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct Service {
    pub id: i64,
    pub project_id: i64,
    pub project_name: String,
    pub name: String,
    /// What runs.
    pub settings: Json<Settings>,
    /// What the UI changed and hasn't applied yet.
    pub draft: Option<Json<Settings>>,
    /// The node it is pinned to while its deployment has a volume (see
    /// `placement`); kept while it has none, so a volume added back, or a
    /// rollback to one, finds its data where it was.
    pub server_id: Option<i64>,
    /// The branch head Meridian last saw, for a repository service.
    pub last_head: Option<String>,
    /// Set while a rollback holds pushes back.
    pub auto_deploy_paused_at: Option<OffsetDateTime>,
    /// When the variables last changed, to tell whether a deploy is due.
    pub variables_changed_at: Option<OffsetDateTime>,
}

/// The service with this id.
pub async fn get(db: impl PgExecutor<'_>, id: i64) -> Result<Option<Service>, sqlx::Error> {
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

/// The repository services with auto-deploy on, paused or not, in id order:
/// the ones whose branch heads are polled.
pub async fn auto_deploying(db: impl PgExecutor<'_>) -> Result<Vec<Service>, sqlx::Error> {
    sqlx::query_as::<_, Service>(
        r#"SELECT services.id, project_id, projects.name AS project_name, services.name,
             settings, draft, server_id, last_head, auto_deploy_paused_at, variables_changed_at
           FROM services JOIN projects ON projects.id = services.project_id
           WHERE settings @> '{"source": {"kind": "repo"}, "auto_deploy": true}'
           ORDER BY services.id"#,
    )
    .fetch_all(db)
    .await
}

/// The services with these ids, in id order.
pub async fn with_ids(db: impl PgExecutor<'_>, ids: &[i64]) -> Result<Vec<Service>, sqlx::Error> {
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
pub async fn domains(db: impl PgExecutor<'_>, service_id: i64) -> Result<Vec<String>, sqlx::Error> {
    sqlx::query_scalar::<_, String>(
        "SELECT name FROM service_domains WHERE service_id = $1 ORDER BY id",
    )
    .bind(service_id)
    .fetch_all(db)
    .await
}

/// Records the branch head Meridian last saw.
pub async fn set_head(
    db: impl PgExecutor<'_>,
    id: i64,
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
    id: i64,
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
    id: i64,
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
