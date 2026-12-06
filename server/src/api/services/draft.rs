//! Staging settings, and dropping what was staged.

use axum::extract::State;
use axum::http::StatusCode;
use sqlx::types::Json as Stored;
use uuid::Uuid;

use super::convert::{changes, settings_in};
use crate::api::model::{DraftInput, ErrorBody, FormErrors, IdParams};
use crate::api::{ApiError, AppState, JsonBody, Path};
use crate::{service, store};

/// Stage settings; nothing deploys until they are applied
#[utoipa::path(
    patch,
    path = "/api/services/{id}/draft",
    operation_id = "updateServiceDraft",
    params(IdParams),
    request_body = DraftInput,
    responses(
        (status = 204, description = "Staged."),
        (status = 404, description = "No such service.", body = ErrorBody),
        (status = 422, description = "The settings have problems, by field: repo, branch, root_dir, dockerfile_path, image, port, health_path, health_timeout, max_retries, volume_path, memory_mib, cpu_millicores or watch_paths.", body = FormErrors),
    )
)]
pub(super) async fn update_service_draft(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<DraftInput>,
) -> Result<StatusCode, ApiError> {
    let next = settings_in(input.settings);
    next.validate()?;
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    // A draft equal to the settings is no draft.
    let draft = (changes(&svc.settings, &next) > 0).then_some(Stored(&next));
    set_draft(&mut tx, svc.id, draft).await?;
    tx.commit().await?;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Drop the staged settings
#[utoipa::path(
    delete,
    path = "/api/services/{id}/draft",
    operation_id = "discardServiceDraft",
    params(IdParams),
    responses(
        (status = 204, description = "Dropped."),
        (status = 404, description = "No such service.", body = ErrorBody),
    )
)]
pub(super) async fn discard_service_draft(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    set_draft(&mut tx, svc.id, None).await?;
    tx.commit().await?;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

async fn set_draft(
    tx: &mut store::Tx,
    id: Uuid,
    draft: Option<Stored<&service::Settings>>,
) -> Result<(), sqlx::Error> {
    let at = store::now();
    sqlx::query("UPDATE services SET draft = $1, updated_at = $2 WHERE id = $3")
        .bind(draft)
        .bind(at)
        .bind(id)
        .execute(&mut **tx)
        .await
        .map(drop)
}
