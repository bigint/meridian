use sqlx::types::Json;
use sqlx::{PgConnection, PgExecutor};
use time::OffsetDateTime;
use uuid::Uuid;

use super::{Kind, Status};
use crate::placement::Want;
use crate::service::Settings;

#[derive(Clone, Debug, sqlx::FromRow)]
pub struct Deployment {
    pub id: Uuid,
    pub service_id: Uuid,
    pub actor_id: Option<Uuid>,
    pub kind: Kind,
    pub commit_sha: Option<String>,
    pub commit_message: Option<String>,
    pub image: Option<String>,
    pub settings: Json<Settings>,
    pub variables: Option<Vec<u8>>,
    pub status: Status,
    pub error: Option<String>,
    pub build_log_cut: bool,
    pub builder_id: Option<Uuid>,
    pub created_at: OffsetDateTime,
    pub started_at: Option<OffsetDateTime>,
    pub finished_at: Option<OffsetDateTime>,
    pub heard_at: Option<OffsetDateTime>,
    pub image_removed_at: Option<OffsetDateTime>,
    /// The nodes it runs on, in id order.
    pub nodes: Option<Vec<Uuid>>,
    /// The regions it was made with, when they changed; the service takes them as it goes live.
    pub regions: Option<Json<Vec<Want>>>,
}

macro_rules! columns {
    () => {
        "id, service_id, actor_id, kind, commit_sha, commit_message, image, settings, variables,
         status, error, build_log_cut, builder_id, created_at, started_at, finished_at, heard_at,
         image_removed_at, nodes, regions"
    };
}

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

pub async fn with_ids(
    db: impl PgExecutor<'_>,
    ids: &[Uuid],
) -> Result<Vec<Deployment>, sqlx::Error> {
    sqlx::query_as::<_, Deployment>(concat!(
        "SELECT ",
        columns!(),
        " FROM deployments WHERE id = ANY($1)"
    ))
    .bind(ids)
    .fetch_all(db)
    .await
}

pub async fn with_build_log(
    conn: &mut PgConnection,
    id: Uuid,
) -> Result<Option<(Deployment, String)>, sqlx::Error> {
    let Some(d) = get(&mut *conn, id).await? else {
        return Ok(None);
    };
    let log = super::build_log::text(&mut *conn, id, d.build_log_cut).await?;
    Ok(Some((d, log)))
}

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

/// Not one of `running`: a build put back in the queue while its builder still runs it isn't handed to it twice.
pub async fn oldest_queued(
    db: impl PgExecutor<'_>,
    running: &[Uuid],
) -> Result<Option<Deployment>, sqlx::Error> {
    sqlx::query_as::<_, Deployment>(concat!(
        "SELECT ",
        columns!(),
        " FROM deployments WHERE status = 'queued' AND NOT (id = ANY($1))
           ORDER BY created_at, id LIMIT 1"
    ))
    .bind(running)
    .fetch_optional(db)
    .await
}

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
