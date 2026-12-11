use axum::extract::State;
use axum::http::StatusCode;
use sqlx::PgConnection;
use uuid::Uuid;

use crate::api::model::{IdParams, ServiceNodesInput};
use crate::api::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::form::FieldErrors;
use crate::{service, store};

pub(super) const MSG_VOLUME_ONE_NODE: &str =
    "A service with a volume runs on one node: its data lives there.";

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
    // Every one picked is a live node, as `servers::live_nodes` reads them.
    let all_live = sqlx::query_scalar::<_, bool>(
        "SELECT COUNT(*) = cardinality($1::uuid[]) FROM servers
           WHERE id = ANY($1) AND deleted_at IS NULL AND node_index IS NOT NULL",
    )
    .bind(&ids)
    .fetch_one(&mut *tx)
    .await?;
    if !all_live {
        return Err(FieldErrors::one("node_ids", "Pick nodes that are still there.").into());
    }
    // Nodes the same as it is set to are no change.
    let staged = (named(&mut tx, id).await? != ids).then_some(ids);
    set_draft_nodes(&mut tx, id, staged.as_deref()).await?;
    tx.commit().await?;
    state.changed(state.service_topics(id));
    Ok(StatusCode::NO_CONTENT)
}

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
