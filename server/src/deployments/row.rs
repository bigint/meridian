//! A deployment as the database keeps it, without its build log, which only
//! the build's own endpoints read.

use sqlx::types::Json;
use sqlx::{PgConnection, PgExecutor};
use time::OffsetDateTime;
use uuid::Uuid;

use super::{Kind, Status};
use crate::service::Settings;

/// A row of `deployments`, its build log aside.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct Deployment {
    pub id: Uuid,
    pub service_id: Uuid,
    /// Who asked for it; `None` is Meridian itself, for a push.
    pub actor_id: Option<Uuid>,
    pub kind: Kind,
    pub commit_sha: Option<String>,
    /// The commit message's first line.
    pub commit_message: Option<String>,
    /// What runs: none until a build pushes one.
    pub image: Option<String>,
    pub settings: Json<Settings>,
    /// The service's variables as they were, sealed as one.
    pub variables: Option<Vec<u8>>,
    pub status: Status,
    pub error: Option<String>,
    pub build_log_cut: bool,
    /// The builder that claimed it.
    pub builder_id: Option<Uuid>,
    pub created_at: OffsetDateTime,
    pub started_at: Option<OffsetDateTime>,
    pub finished_at: Option<OffsetDateTime>,
    /// When its builder last posted, a log line or a heartbeat.
    pub heard_at: Option<OffsetDateTime>,
    /// When its image was given up, to be deleted from its builder's
    /// registry: it no longer deploys.
    pub image_removed_at: Option<OffsetDateTime>,
    /// The nodes it runs on, by server id, in id order: the ones its
    /// service was set to when it started deploying (see `placement`).
    pub nodes: Option<Vec<Uuid>>,
}

/// Every column of [`Deployment`], for a `SELECT` or a `RETURNING`.
macro_rules! columns {
    () => {
        "id, service_id, actor_id, kind, commit_sha, commit_message, image, settings, variables,
         status, error, build_log_cut, builder_id, created_at, started_at, finished_at, heard_at,
         image_removed_at, nodes"
    };
}

/// The deployment with this id.
pub async fn get(db: impl PgExecutor<'_>, id: Uuid) -> Result<Option<Deployment>, sqlx::Error> {
    sqlx::query_as::<_, Deployment>(concat!(
        "SELECT ",
        columns!(),
        " FROM deployments WHERE id = $1"
    ))
    .bind(id)
    .fetch_optional(db)
    .await
}

/// The deployment with this id, and its build log.
pub async fn with_build_log(
    db: impl PgExecutor<'_>,
    id: Uuid,
) -> Result<Option<(Deployment, String)>, sqlx::Error> {
    #[derive(sqlx::FromRow)]
    struct Row {
        #[sqlx(flatten)]
        deployment: Deployment,
        build_log: String,
    }
    let row = sqlx::query_as::<_, Row>(concat!(
        "SELECT ",
        columns!(),
        ", build_log FROM deployments WHERE id = $1"
    ))
    .bind(id)
    .fetch_optional(db)
    .await?;
    Ok(row.map(|r| (r.deployment, r.build_log)))
}

/// The service's newest active deployment: what runs.
pub async fn active(
    db: impl PgExecutor<'_>,
    service_id: Uuid,
) -> Result<Option<Deployment>, sqlx::Error> {
    sqlx::query_as::<_, Deployment>(concat!(
        "SELECT ",
        columns!(),
        " FROM deployments WHERE service_id = $1 AND status = 'active'
              ORDER BY id DESC LIMIT 1"
    ))
    .bind(service_id)
    .fetch_optional(db)
    .await
}

/// The deployment a node should run: the newest deploying one, else the
/// active one.
pub async fn current(
    db: impl PgExecutor<'_>,
    service_id: Uuid,
) -> Result<Option<Deployment>, sqlx::Error> {
    sqlx::query_as::<_, Deployment>(concat!(
        "SELECT ",
        columns!(),
        " FROM deployments WHERE service_id = $1 AND status IN ('deploying', 'active')
              ORDER BY CASE status WHEN 'deploying' THEN 0 ELSE 1 END, id DESC LIMIT 1"
    ))
    .bind(service_id)
    .fetch_optional(db)
    .await
}

/// The service's newest deployment past `after`, if given, still on its way: queued,
/// building or deploying.
pub async fn coming(
    db: impl PgExecutor<'_>,
    service_id: Uuid,
    after: Option<Uuid>,
) -> Result<Option<Deployment>, sqlx::Error> {
    sqlx::query_as::<_, Deployment>(concat!(
        "SELECT ",
        columns!(),
        " FROM deployments WHERE service_id = $1 AND ($2::uuid IS NULL OR id > $2)
              AND status IN ('queued', 'building', 'deploying')
              ORDER BY id DESC LIMIT 1"
    ))
    .bind(service_id)
    .bind(after)
    .fetch_optional(db)
    .await
}

/// The oldest queued deployment, the next a builder claims.
pub async fn oldest_queued(db: impl PgExecutor<'_>) -> Result<Option<Deployment>, sqlx::Error> {
    sqlx::query_as::<_, Deployment>(concat!(
        "SELECT ",
        columns!(),
        " FROM deployments WHERE status = 'queued' ORDER BY created_at, id LIMIT 1"
    ))
    .fetch_optional(db)
    .await
}

/// When the service's newest deployment was made, and the variables it
/// sealed, if it has one.
pub async fn newest_snapshot(
    db: impl PgExecutor<'_>,
    service_id: Uuid,
) -> Result<Option<(OffsetDateTime, Option<Vec<u8>>)>, sqlx::Error> {
    sqlx::query_as::<_, (OffsetDateTime, Option<Vec<u8>>)>(
        "SELECT created_at, variables
           FROM deployments WHERE service_id = $1 ORDER BY id DESC LIMIT 1",
    )
    .bind(service_id)
    .fetch_optional(db)
    .await
}

/// A deployment to make.
pub(super) struct New<'a> {
    pub service_id: Uuid,
    pub actor_id: Option<Uuid>,
    pub kind: Kind,
    pub commit_sha: Option<&'a str>,
    pub commit_message: Option<&'a str>,
    pub image: Option<&'a str>,
    pub settings: &'a Settings,
    pub variables: Option<&'a [u8]>,
    pub status: Status,
    pub created_at: OffsetDateTime,
}

/// Makes a deployment and returns it. One made deploying runs on its
/// service's nodes as they are set now.
pub(super) async fn create(
    conn: &mut PgConnection,
    new: New<'_>,
) -> Result<Deployment, sqlx::Error> {
    sqlx::query_as::<_, Deployment>(concat!(
        "INSERT INTO deployments (service_id, actor_id, kind, commit_sha, commit_message, image,
           settings, variables, status, created_at, nodes)
         VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10,
           CASE WHEN $9::text = 'deploying' THEN (SELECT array_agg(server_id ORDER BY server_id)
             FROM service_nodes WHERE service_id = $1) END)
         RETURNING ",
        columns!()
    ))
    .bind(new.service_id)
    .bind(new.actor_id)
    .bind(new.kind)
    .bind(new.commit_sha)
    .bind(new.commit_message)
    .bind(new.image)
    .bind(Json(new.settings))
    .bind(new.variables)
    .bind(new.status)
    .bind(new.created_at)
    .fetch_one(conn)
    .await
}

/// Cancels the service's queued deployments but `keep`.
pub(super) async fn cancel_queued(
    db: impl PgExecutor<'_>,
    service_id: Uuid,
    keep: Option<Uuid>,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "UPDATE deployments SET status = 'cancelled', finished_at = $1
         WHERE service_id = $2 AND status = 'queued' AND id IS DISTINCT FROM $3",
    )
    .bind(now)
    .bind(service_id)
    .bind(keep)
    .execute(db)
    .await
    .map(drop)
}

/// Cancels the service's deploying deployments older than `newer`, which
/// replaces them: they never go live, and none is left for a node to fall
/// back to should `newer` fail.
pub async fn cancel_older_deploying(
    db: impl PgExecutor<'_>,
    service_id: Uuid,
    newer: Uuid,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "UPDATE deployments SET status = 'cancelled', finished_at = $1
         WHERE service_id = $2 AND status = 'deploying' AND id < $3",
    )
    .bind(now)
    .bind(service_id)
    .bind(newer)
    .execute(db)
    .await
    .map(drop)
}

/// Moves a queued or building deployment to cancelled, as finished at `now`,
/// and returns it; `None` when it is past building, or isn't there.
pub(super) async fn cancel(
    db: impl PgExecutor<'_>,
    id: Uuid,
    now: OffsetDateTime,
) -> Result<Option<Deployment>, sqlx::Error> {
    sqlx::query_as::<_, Deployment>(concat!(
        "UPDATE deployments SET status = 'cancelled', error = NULL, finished_at = $1
         WHERE id = $2 AND status IN ('queued', 'building')
         RETURNING ",
        columns!()
    ))
    .bind(now)
    .bind(id)
    .fetch_optional(db)
    .await
}

/// Moves a deployment to `status` with `error`, as finished at `now`.
pub async fn set_status(
    db: impl PgExecutor<'_>,
    id: Uuid,
    status: Status,
    error: Option<&str>,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query("UPDATE deployments SET status = $1, error = $2, finished_at = $3 WHERE id = $4")
        .bind(status)
        .bind(error)
        .bind(now)
        .bind(id)
        .execute(db)
        .await
        .map(drop)
}
