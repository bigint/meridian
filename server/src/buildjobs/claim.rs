//! `POST /agent/builds/claim`: the oldest queued deployment, for this
//! builder.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use meridian_proto::build::BuildJob;

use super::{Builder, image_ref};
use crate::api::{ApiError, AppState};
use crate::{deployments, service, store};

/// Moves the oldest queued deployment to building, for this builder: 200
/// with the job, or 204 when nothing is queued.
pub(super) async fn claim(
    State(state): State<AppState>,
    builder: Builder,
) -> Result<Response, ApiError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    let Some(d) = deployments::oldest_queued(&mut *tx).await? else {
        return Ok(StatusCode::NO_CONTENT.into_response());
    };
    let svc = service::get(&mut *tx, d.service_id)
        .await?
        .ok_or(sqlx::Error::RowNotFound)?;
    let at = now.unix_timestamp();
    sqlx::query!(
        "UPDATE deployments SET status = 'building', started_at = ?, builder_id = ?
         WHERE id = ? AND status = 'queued'",
        at,
        builder.server.id,
        d.id
    )
    .execute(&mut *tx)
    .await?;
    tx.commit().await?;
    let settings = &d.settings;
    let job = BuildJob {
        id: d.id,
        repo: settings.source.repo.clone(),
        commit: d.commit_sha.clone(),
        root_dir: settings.source.root_dir.clone(),
        build_command: settings.build_command.clone(),
        start_command: settings.start_command.clone(),
        image: image_ref(builder.mesh_index, svc.project_id, svc.id, d.id),
    };
    state.live.changed();
    Ok(Json(job).into_response())
}
