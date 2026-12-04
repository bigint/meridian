//! A deployment as the database keeps it, without its build log, which only
//! the build's own endpoints read.

use sqlx::types::Json;
use sqlx::{SqliteConnection, SqliteExecutor};
use time::OffsetDateTime;

use super::{Kind, Status};
use crate::service::Settings;

/// A row of `deployments`, its build log aside.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct Deployment {
    pub id: i64,
    pub service_id: i64,
    /// Who asked for it; `None` is Meridian itself, for a push.
    pub actor_id: Option<i64>,
    pub kind: Kind,
    pub commit_sha: String,
    pub commit_message: String,
    /// What runs: empty until a build pushes one.
    pub image: String,
    pub settings: Json<Settings>,
    /// The service's variables as they were, sealed as one.
    pub variables: Option<Vec<u8>>,
    pub status: Status,
    pub error: Option<String>,
    pub build_log_cut: bool,
    /// The builder that claimed it.
    pub builder_id: Option<i64>,
    pub created_at: OffsetDateTime,
    pub started_at: Option<OffsetDateTime>,
    pub finished_at: Option<OffsetDateTime>,
    /// When its builder last posted, a log line or a heartbeat.
    pub heard_at: Option<OffsetDateTime>,
}

/// The deployment with this id.
pub async fn get(db: impl SqliteExecutor<'_>, id: i64) -> Result<Option<Deployment>, sqlx::Error> {
    sqlx::query_as!(
        Deployment,
        r#"SELECT id, service_id, actor_id, kind AS "kind: Kind", commit_sha, commit_message,
             image, settings AS "settings: Json<Settings>", variables, status AS "status: Status",
             error, build_log_cut, builder_id, created_at, started_at, finished_at, heard_at
           FROM deployments WHERE id = ?"#,
        id
    )
    .fetch_optional(db)
    .await
}

/// The service's newest active deployment: what runs.
pub async fn active(
    db: impl SqliteExecutor<'_>,
    service_id: i64,
) -> Result<Option<Deployment>, sqlx::Error> {
    sqlx::query_as!(
        Deployment,
        r#"SELECT id, service_id, actor_id, kind AS "kind: Kind", commit_sha, commit_message,
             image, settings AS "settings: Json<Settings>", variables, status AS "status: Status",
             error, build_log_cut, builder_id, created_at, started_at, finished_at, heard_at
           FROM deployments WHERE service_id = ? AND status = 'active'
           ORDER BY id DESC LIMIT 1"#,
        service_id
    )
    .fetch_optional(db)
    .await
}

/// The deployment a node should run: the newest deploying one, else the
/// active one.
pub async fn current(
    db: impl SqliteExecutor<'_>,
    service_id: i64,
) -> Result<Option<Deployment>, sqlx::Error> {
    sqlx::query_as!(
        Deployment,
        r#"SELECT id, service_id, actor_id, kind AS "kind: Kind", commit_sha, commit_message,
             image, settings AS "settings: Json<Settings>", variables, status AS "status: Status",
             error, build_log_cut, builder_id, created_at, started_at, finished_at, heard_at
           FROM deployments WHERE service_id = ? AND status IN ('deploying', 'active')
           ORDER BY CASE status WHEN 'deploying' THEN 0 ELSE 1 END, id DESC LIMIT 1"#,
        service_id
    )
    .fetch_optional(db)
    .await
}

/// The oldest queued deployment, the next a builder claims.
pub async fn oldest_queued(db: impl SqliteExecutor<'_>) -> Result<Option<Deployment>, sqlx::Error> {
    sqlx::query_as!(
        Deployment,
        r#"SELECT id, service_id, actor_id, kind AS "kind: Kind", commit_sha, commit_message,
             image, settings AS "settings: Json<Settings>", variables, status AS "status: Status",
             error, build_log_cut, builder_id, created_at, started_at, finished_at, heard_at
           FROM deployments WHERE status = 'queued' ORDER BY created_at, id LIMIT 1"#
    )
    .fetch_optional(db)
    .await
}

/// When the service's newest deployment was made, and the variables it
/// sealed, if it has one.
pub async fn newest_snapshot(
    db: impl SqliteExecutor<'_>,
    service_id: i64,
) -> Result<Option<(OffsetDateTime, Option<Vec<u8>>)>, sqlx::Error> {
    let row = sqlx::query!(
        r#"SELECT created_at AS "created_at: OffsetDateTime", variables
           FROM deployments WHERE service_id = ? ORDER BY id DESC LIMIT 1"#,
        service_id
    )
    .fetch_optional(db)
    .await?;
    Ok(row.map(|r| (r.created_at, r.variables)))
}

/// A deployment to make.
pub(super) struct New<'a> {
    pub service_id: i64,
    pub actor_id: Option<i64>,
    pub kind: Kind,
    pub commit_sha: &'a str,
    pub commit_message: &'a str,
    pub image: &'a str,
    pub settings: &'a Settings,
    pub variables: Option<&'a [u8]>,
    pub status: Status,
    pub created_at: OffsetDateTime,
}

/// Makes a deployment and returns it.
pub(super) async fn create(
    conn: &mut SqliteConnection,
    new: New<'_>,
) -> Result<Deployment, sqlx::Error> {
    let settings = Json(new.settings);
    let at = new.created_at.unix_timestamp();
    let id = sqlx::query_scalar!(
        "INSERT INTO deployments (service_id, actor_id, kind, commit_sha, commit_message, image,
           settings, variables, status, created_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
         RETURNING id AS \"id!\"",
        new.service_id,
        new.actor_id,
        new.kind,
        new.commit_sha,
        new.commit_message,
        new.image,
        settings,
        new.variables,
        new.status,
        at
    )
    .fetch_one(&mut *conn)
    .await?;
    get(&mut *conn, id).await?.ok_or(sqlx::Error::RowNotFound)
}

/// Cancels the service's queued deployments but `keep`.
pub(super) async fn cancel_queued(
    db: impl SqliteExecutor<'_>,
    service_id: i64,
    keep: i64,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let at = now.unix_timestamp();
    sqlx::query!(
        "UPDATE deployments SET status = 'cancelled', finished_at = ?
         WHERE service_id = ? AND status = 'queued' AND id != ?",
        at,
        service_id,
        keep
    )
    .execute(db)
    .await
    .map(drop)
}

/// Moves a deployment to `status` with `error`, as finished at `now`.
pub async fn set_status(
    db: impl SqliteExecutor<'_>,
    id: i64,
    status: Status,
    error: Option<&str>,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let at = now.unix_timestamp();
    sqlx::query!(
        "UPDATE deployments SET status = ?, error = ?, finished_at = ? WHERE id = ?",
        status,
        error,
        at,
        id
    )
    .execute(db)
    .await
    .map(drop)
}
