//! A handed-out image is given up at once, so no rollback to it can start before the delete.

use std::collections::HashSet;
use uuid::Uuid;

use axum::Json;
use axum::body::Body;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use meridian_proto::build::{
    MAX_PRUNE_BATCH, MAX_PRUNE_BYTES, PruneImage, PruneList, PruneRequest, Pruned,
};
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::{Builder, read_json, repository, tag};
use crate::api::{ApiError, AppState};
use crate::store;

/// A service's newest live deployments that keep their image, to roll back to.
const KEEP: i64 = 5;

pub(super) async fn prune(
    State(state): State<AppState>,
    builder: Builder,
    body: Body,
) -> Result<Response, ApiError> {
    let request: PruneRequest = match read_json(body, MAX_PRUNE_BYTES).await {
        Ok(request) => request,
        Err(refused) => return Ok(refused),
    };
    let dead_repositories = dead_repositories(state.store.read(), &request.repositories).await?;
    let mut tx = state.store.write().await?;
    let images = hand_out(&mut tx, builder.server.id, store::now()).await?;
    tx.commit().await?;
    Ok(Json(PruneList {
        images,
        dead_repositories,
    })
    .into_response())
}

/// Only images handed out to this builder count.
pub(super) async fn pruned(
    State(state): State<AppState>,
    builder: Builder,
    body: Body,
) -> Result<Response, ApiError> {
    let pruned: Pruned = match read_json(body, MAX_PRUNE_BYTES).await {
        Ok(pruned) => pruned,
        Err(refused) => return Ok(refused),
    };
    if pruned.deployments.is_empty() {
        return Ok(StatusCode::NO_CONTENT.into_response());
    }
    let mut tx = state.store.write().await?;
    sqlx::query(
        "UPDATE deployments SET image_pruned_at = $1
         WHERE builder_id = $2 AND id = ANY($3)
           AND image_removed_at IS NOT NULL AND image_pruned_at IS NULL",
    )
    .bind(store::now())
    .bind(builder.server.id)
    .bind(&pruned.deployments)
    .execute(&mut *tx)
    .await?;
    tx.commit().await?;
    Ok(StatusCode::NO_CONTENT.into_response())
}

async fn hand_out(
    conn: &mut PgConnection,
    builder_id: Uuid,
    now: OffsetDateTime,
) -> Result<Vec<PruneImage>, sqlx::Error> {
    let batch = i64::try_from(MAX_PRUNE_BATCH).unwrap_or(i64::MAX);
    let mut rows = sqlx::query_as::<_, Row>(
        "SELECT d.id, d.image, s.project_id, s.id FROM deployments d
           JOIN services s ON s.id = d.service_id
         WHERE d.builder_id = $1 AND d.image_removed_at IS NOT NULL
           AND d.image_pruned_at IS NULL
         ORDER BY d.id LIMIT $2",
    )
    .bind(builder_id)
    .bind(batch)
    .fetch_all(&mut *conn)
    .await?;
    let room = batch - i64::try_from(rows.len()).unwrap_or(batch);
    if room > 0 {
        let new = unkept(conn, builder_id, room).await?;
        let ids: Vec<Uuid> = new.iter().map(|(id, ..)| *id).collect();
        if !ids.is_empty() {
            sqlx::query(
                "UPDATE deployments SET image_removed_at = $1
                 WHERE image_removed_at IS NULL
                   AND (id = ANY($2) OR image IN (
                     SELECT image FROM deployments WHERE id = ANY($2) AND image IS NOT NULL))",
            )
            .bind(now)
            .bind(&ids)
            .execute(&mut *conn)
            .await?;
        }
        rows.extend(new);
    }
    Ok(rows
        .into_iter()
        .map(|(id, image, project, service)| PruneImage {
            deployment: id,
            // Where it was pushed: the service may have moved to another project since.
            repository: image
                .as_deref()
                .and_then(pushed_to)
                .unwrap_or_else(|| repository(project, service)),
            tag: tag(id),
        })
        .collect())
}

/// A deployment, its image, and its service's project and id.
type Row = (Uuid, Option<String>, Uuid, Uuid);

/// The repository in a built image's reference, as `buildjobs::image_ref` made it.
fn pushed_to(image: &str) -> Option<String> {
    let (_, rest) = image.split_once('/')?;
    let (name, _) = rest.split_once(':')?;
    parse_repository(name).map(|(project, service)| repository(project, service))
}

/// Images are named by their `d<deployment>` tag, whichever deployment runs them.
async fn unkept(
    conn: &mut PgConnection,
    builder_id: Uuid,
    limit: i64,
) -> Result<Vec<Row>, sqlx::Error> {
    sqlx::query_as::<_, Row>(
        "WITH kept AS (
           SELECT image FROM deployments
            WHERE status IN ('deploying', 'active') AND image IS NOT NULL
           UNION ALL
           SELECT image FROM (
             SELECT image, row_number() OVER (PARTITION BY service_id ORDER BY id DESC) AS n
               FROM deployments WHERE status IN ('active', 'removed') AND image IS NOT NULL
           ) newest WHERE n <= $2
           UNION ALL
           SELECT d.image FROM placements p JOIN deployments d ON d.id = p.deployment_id
           UNION ALL
           SELECT image FROM placements WHERE image IS NOT NULL
         ), kept_ids AS (
           SELECT substring(image FROM ':d([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})(@|$)')::UUID AS id FROM kept
         )
         SELECT d.id, d.image, s.project_id, s.id FROM deployments d
           JOIN services s ON s.id = d.service_id
         WHERE d.builder_id = $1 AND d.image_removed_at IS NULL
           AND d.status NOT IN ('queued', 'building')
           AND NOT EXISTS (SELECT 1 FROM kept_ids k WHERE k.id = d.id)
         ORDER BY d.id LIMIT $3",
    )
    .bind(builder_id)
    .bind(KEEP)
    .bind(limit)
    .fetch_all(conn)
    .await
}

async fn dead_repositories(
    db: impl sqlx::PgExecutor<'_>,
    names: &[String],
) -> Result<Vec<String>, sqlx::Error> {
    let parsed: Vec<(Uuid, Uuid)> = names
        .iter()
        .filter_map(|name| parse_repository(name))
        .collect::<HashSet<_>>()
        .into_iter()
        .collect();
    if parsed.is_empty() {
        return Ok(Vec::new());
    }
    let (projects, services): (Vec<Uuid>, Vec<Uuid>) = parsed.into_iter().unzip();
    // By the service alone: one moved to another project keeps the images it was built with.
    let gone = sqlx::query_as::<_, (Uuid, Uuid)>(
        "SELECT r.project, r.service FROM UNNEST($1::UUID[], $2::UUID[]) AS r(project, service)
         WHERE NOT EXISTS (SELECT 1 FROM services s WHERE s.id = r.service)
         ORDER BY r.project, r.service",
    )
    .bind(&projects)
    .bind(&services)
    .fetch_all(db)
    .await?;
    Ok(gone
        .into_iter()
        .map(|(project, service)| repository(project, service))
        .collect())
}

fn parse_repository(name: &str) -> Option<(Uuid, Uuid)> {
    let (project, service) = (name.get(..36)?, name.get(36..)?.strip_prefix('-')?);
    let project: Uuid = project.parse().ok()?;
    let service: Uuid = service.parse().ok()?;
    (repository(project, service) == name).then_some((project, service))
}
