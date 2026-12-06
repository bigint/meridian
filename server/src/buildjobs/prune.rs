//! `POST /agent/builds/prune` and `POST /agent/builds/pruned`: which images
//! a builder's registry may let go of, and which it did.
//!
//! A deployment's image stays while Meridian may still deploy it: it is a
//! service's active or deploying image, or among the images of the
//! service's newest [`KEEP`] deployments that went live (the ones a rollback
//! brings back), or a placement on a node still runs it. Queued and
//! building deployments keep their tag, still to be pushed. Every other
//! image a builder built goes, and every image of a service that is gone.
//!
//! An image handed out to delete is given up at once: a rollback to it is
//! refused from then on, so none can start between the list and the
//! delete. It is listed again until the builder says it is gone.

use std::collections::HashSet;
use uuid::Uuid;

use axum::Json;
use axum::body::Body;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use meridian_proto::build::{
    MAX_PRUNE_BATCH, MAX_PRUNE_BYTES, MAX_PRUNE_REPOSITORIES, PruneImage, PruneList, PruneRequest,
    Pruned,
};
use serde::de::DeserializeOwned;
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::log::read_capped;
use super::{Builder, refuse, repository, tag};
use crate::api::{ApiError, AppState};
use crate::store;

/// How many of a service's newest deployments that went live keep their
/// image, to roll back to.
const KEEP: i64 = 5;

/// The images this builder may delete, now given up, and the repositories
/// of its request whose service is gone.
pub(super) async fn prune(
    State(state): State<AppState>,
    builder: Builder,
    body: Body,
) -> Result<Response, ApiError> {
    let request: PruneRequest = match read_json(body).await {
        Ok(request) => request,
        Err(refused) => return Ok(refused),
    };
    if request.repositories.len() > MAX_PRUNE_REPOSITORIES {
        return Ok(refuse(
            StatusCode::PAYLOAD_TOO_LARGE,
            "Too many repositories.",
        ));
    }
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

/// Records the deployments whose images are gone from this builder's
/// registry; only images handed out to it count.
pub(super) async fn pruned(
    State(state): State<AppState>,
    builder: Builder,
    body: Body,
) -> Result<Response, ApiError> {
    let pruned: Pruned = match read_json(body).await {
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

/// A JSON body of at most [`MAX_PRUNE_BYTES`], or the 400 that refuses it.
async fn read_json<T: DeserializeOwned>(body: Body) -> Result<T, Response> {
    let unreadable = || refuse(StatusCode::BAD_REQUEST, "The request couldn't be read.");
    let body = read_capped(body, MAX_PRUNE_BYTES)
        .await
        .map_err(|_| unreadable())?;
    serde_json::from_slice(&body).map_err(|_| unreadable())
}

/// Up to [`MAX_PRUNE_BATCH`] images for this builder to delete: first
/// those handed out before and not yet gone, then new ones, given up as of
/// `now` along with every deployment that shares their image.
async fn hand_out(
    conn: &mut PgConnection,
    builder_id: Uuid,
    now: OffsetDateTime,
) -> Result<Vec<PruneImage>, sqlx::Error> {
    let batch = i64::try_from(MAX_PRUNE_BATCH).unwrap_or(i64::MAX);
    let mut rows = sqlx::query_as::<_, (Uuid, Uuid, Uuid)>(
        "SELECT d.id, s.project_id, s.id FROM deployments d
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
        let ids: Vec<Uuid> = new.iter().map(|(id, _, _)| *id).collect();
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
        .map(|(id, project, service)| PruneImage {
            deployment: id,
            repository: repository(project, service),
            tag: tag(id),
        })
        .collect())
}

/// Up to `limit` deployments this builder built whose image no longer has
/// to stay, oldest first: with the deployment, its project and service.
///
/// Every image that stays is named by its tag, `d<deployment>`, whichever
/// deployment runs it: a rollback's or a redeploy's image is the one an
/// earlier deployment built. A placement's image is read the same way, as
/// its node reported it.
async fn unkept(
    conn: &mut PgConnection,
    builder_id: Uuid,
    limit: i64,
) -> Result<Vec<(Uuid, Uuid, Uuid)>, sqlx::Error> {
    sqlx::query_as::<_, (Uuid, Uuid, Uuid)>(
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
         SELECT d.id, s.project_id, s.id FROM deployments d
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

/// The repositories among `names` that are a service's, `<project>-<service>`,
/// when that service is gone.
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
    let gone = sqlx::query_as::<_, (Uuid, Uuid)>(
        "SELECT r.project, r.service FROM UNNEST($1::UUID[], $2::UUID[]) AS r(project, service)
         WHERE NOT EXISTS (
           SELECT 1 FROM services s WHERE s.id = r.service AND s.project_id = r.project)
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

/// The project and service a repository's name, `<project>-<service>`,
/// is for; `None` for any other name, or one not written as Meridian
/// writes it.
fn parse_repository(name: &str) -> Option<(Uuid, Uuid)> {
    let (project, service) = (name.get(..36)?, name.get(36..)?.strip_prefix('-')?);
    let project: Uuid = project.parse().ok()?;
    let service: Uuid = service.parse().ok()?;
    (repository(project, service) == name).then_some((project, service))
}
