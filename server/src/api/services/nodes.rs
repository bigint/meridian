//! The nodes a service runs on: one by default, which Meridian picks on its
//! first deploy, or more to run it in several places. A change is staged,
//! and deploys with the service's other staged changes.

use axum::extract::State;
use axum::http::StatusCode;
use sqlx::PgConnection;
use uuid::Uuid;

use crate::api::model::{ErrorBody, FormErrors, IdParams, ServiceNodesInput};
use crate::api::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::form::FieldErrors;
use crate::{servers, service, store};

/// Why a service with a volume can't run on more than one node.
pub(super) const MSG_VOLUME_ONE_NODE: &str =
    "A service with a volume runs on one node: its data lives there.";

/// The nodes `service` is set to run on, by server id, in id order; none
/// before its first deploy places it.
pub(super) async fn named(
    conn: &mut PgConnection,
    service: Uuid,
) -> Result<Vec<Uuid>, sqlx::Error> {
    sqlx::query_scalar::<_, Uuid>(
        "SELECT server_id FROM service_nodes WHERE service_id = $1 ORDER BY server_id",
    )
    .bind(service)
    .fetch_all(conn)
    .await
}

/// Stage the nodes a service runs on; nothing moves until they are applied
///
/// It runs a copy on each of them. Applying deploys it: copies start on the
/// new nodes, and the ones left out keep serving until the new ones are
/// healthy. A service with a volume runs on one node; moving it stops it on
/// the old one and copies its data to the new one, and a move that fails
/// starts it on the old one again. Nodes the same as it is set to are no
/// change.
#[utoipa::path(
    put,
    path = "/api/services/{id}/nodes",
    operation_id = "putServiceNodes",
    params(IdParams),
    request_body = ServiceNodesInput,
    responses(
        (status = 204, description = "Staged."),
        (status = 404, description = "No such service.", body = ErrorBody),
        (status = 422, description = "The form has problems, by field: node_ids.", body = FormErrors),
    )
)]
pub(super) async fn put_service_nodes(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<ServiceNodesInput>,
) -> Result<StatusCode, ApiError> {
    let mut ids = input.node_ids;
    ids.sort_unstable();
    ids.dedup();
    if ids.is_empty() {
        return Err(FieldErrors::one("node_ids", "Pick at least one node.").into());
    }
    let mut tx = state.store.write().await?;
    let svc = service::get(&mut *tx, id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    let with_volume =
        svc.settings.has_volume() || svc.draft.as_ref().is_some_and(|d| d.has_volume());
    if with_volume && ids.len() > 1 {
        return Err(FieldErrors::one("node_ids", MSG_VOLUME_ONE_NODE).into());
    }
    let live = servers::live_nodes(&mut *tx).await?;
    if ids.iter().any(|id| !live.iter().any(|n| n.id == *id)) {
        return Err(FieldErrors::one("node_ids", "Pick nodes that are still there.").into());
    }
    // Nodes the same as it is set to are no change.
    let staged = (named(&mut tx, id).await? != ids).then_some(ids);
    set_draft_nodes(&mut tx, id, staged.as_deref()).await?;
    tx.commit().await?;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Stages `nodes` for `service`; `None` drops what was staged.
pub(super) async fn set_draft_nodes(
    conn: &mut PgConnection,
    service: Uuid,
    nodes: Option<&[Uuid]>,
) -> Result<(), sqlx::Error> {
    sqlx::query("UPDATE services SET draft_nodes = $1, updated_at = $2 WHERE id = $3")
        .bind(nodes)
        .bind(store::now())
        .bind(service)
        .execute(conn)
        .await
        .map(drop)
}
