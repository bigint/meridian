use axum::extract::State;
use axum::http::StatusCode;
use sqlx::types::Json as Stored;
use uuid::Uuid;

use super::convert::{changes, settings_in};
use super::regions::{self, MSG_VOLUME_ONE_REGION, copies};
use crate::api::model::{DraftInput, IdParams};
use crate::api::{ApiError, AppState, JsonBody, Path};
use crate::form::FieldErrors;
use crate::placement::wants;
use crate::{service, store};

/// Stage settings; nothing deploys until they are applied
pub(super) async fn update_service_draft(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<DraftInput>,
) -> Result<StatusCode, ApiError> {
    let mut next = settings_in(input.settings);
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    // The volume changes only from its own page.
    next.volume_path.clone_from(&svc.settings.volume_path);
    next.volume_id = svc.settings.volume_id;
    next.validate()?;
    // A volume lives on one server: a service with more copies must drop to one first.
    let on = match &svc.draft_regions {
        Some(staged) => copies(staged),
        None => copies(&wants(&mut tx, id).await?),
    };
    if next.has_volume() && on > 1 {
        return Err(FieldErrors::one("volume_path", MSG_VOLUME_ONE_REGION).into());
    }
    // A draft equal to the settings is no draft.
    let draft = (changes(&svc.settings, &next) > 0).then_some(Stored(&next));
    set_draft(&mut tx, svc.id, draft).await?;
    tx.commit().await?;
    state.changed(state.service_topics(svc.id));
    Ok(StatusCode::NO_CONTENT)
}

/// Drop the staged settings and regions
pub(super) async fn discard_service_draft(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    set_draft(&mut tx, svc.id, None).await?;
    regions::set_draft_regions(&mut tx, svc.id, None).await?;
    tx.commit().await?;
    state.changed(state.service_topics(svc.id));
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
