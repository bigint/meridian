use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use sqlx::PgConnection;
use std::collections::HashMap;
use time::OffsetDateTime;
use uuid::Uuid;

use super::{deploy_error, deployed, nodes};
use crate::api::model::{Created, IdParams, VolumeInput};
use crate::api::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::deployments::{self, Deployment, Volume};
use crate::form::FieldErrors;
use crate::{desired, service, store};

async fn done(state: &AppState, id: Uuid, d: Option<Deployment>) -> Response {
    let Some(d) = d else {
        state.changed(state.service_topics(id));
        return StatusCode::NO_CONTENT.into_response();
    };
    deployed(state, &d).await;
    (StatusCode::CREATED, Json(Created { id: d.id })).into_response()
}

/// Attach a volume, or mount it at a new path; deploys it alone, or saves it for the next deploy
pub(super) async fn put_service_volume(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<VolumeInput>,
) -> Result<Response, ApiError> {
    let path = input.path.trim().to_owned();
    if let Err(message) = service::check_volume_path(&path) {
        return Err(FieldErrors::one("path", message).into());
    }
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    // A new path keeps the data; a new volume starts empty.
    // Settings from before volume ids name the volume after the service, as nodes do.
    let id_now = svc
        .settings
        .volume_path
        .as_ref()
        .map(|_| svc.settings.volume_id.unwrap_or(svc.id));
    let volume = Volume {
        path,
        id: match id_now {
            Some(id) => id,
            None => {
                sqlx::query_scalar::<_, Uuid>("SELECT uuidv7()")
                    .fetch_one(&mut *tx)
                    .await?
            }
        },
    };
    // Nodes staged for the next deploy count: it runs there next.
    let on = match &svc.draft_nodes {
        Some(staged) => staged.clone(),
        None => nodes::named(&mut tx, id).await?,
    };
    let node = match input.node_id {
        _ if on.len() < 2 => None,
        None => {
            return Err(FieldErrors::one("node_id", "Pick the node that keeps the volume.").into());
        }
        Some(node) if !on.contains(&node) => {
            return Err(FieldErrors::one("node_id", "Pick one of the nodes it runs on.").into());
        }
        Some(node) => Some(node),
    };
    let d = deployments::change_volume(&mut tx, &svc, Some(&volume), node, user.id, store::now())
        .await
        .map_err(|err| deploy_error(err, "service"))?;
    tx.commit().await?;
    Ok(done(&state, id, d).await)
}

/// Remove the volume; its data is deleted once nothing mounts it
pub(super) async fn delete_service_volume(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Response, ApiError> {
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    if svc.settings.volume_path.is_none() {
        return Err(FieldErrors::one("volume", "It has no volume.").into());
    }
    let now = store::now();
    let volume = svc.settings.volume_id.unwrap_or(svc.id);
    let d = deployments::change_volume(&mut tx, &svc, None, None, user.id, now)
        .await
        .map_err(|err| deploy_error(err, "service"))?;
    service::remember_dropped(&mut tx, volume, svc.id, now).await?;
    tx.commit().await?;
    Ok(done(&state, id, d).await)
}

/// Each service's volume as its node last measured it: bytes, and when.
pub(crate) async fn measured(
    conn: &mut PgConnection,
    services: &[Uuid],
) -> Result<HashMap<Uuid, (i64, OffsetDateTime)>, sqlx::Error> {
    let keys: HashMap<String, Uuid> = services.iter().map(|id| (desired::key(*id), *id)).collect();
    let names: Vec<&str> = keys.keys().map(String::as_str).collect();
    let rows = sqlx::query_as::<_, (String, i64, OffsetDateTime)>(
        "SELECT DISTINCT ON (unit_key) unit_key, volume_bytes, volume_measured_at
           FROM unit_reports
           WHERE unit_key = ANY($1) AND volume_bytes IS NOT NULL
           ORDER BY unit_key, volume_measured_at DESC",
    )
    .bind(&names)
    .fetch_all(conn)
    .await?;
    Ok(rows
        .into_iter()
        .filter_map(|(key, bytes, at)| Some((*keys.get(&key)?, (bytes, at))))
        .collect())
}
