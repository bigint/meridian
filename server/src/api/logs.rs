use axum::Json;
use axum::extract::State;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{IdParams, LogContainers, LogView, PlacementLogView, TrafficView};
use super::{ApiError, AppState, Path, SignedIn};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(service_logs))
        .routes(routes!(service_log_containers))
        .routes(routes!(placement_logs))
        .routes(routes!(fleet_traffic))
}

/// A service's logs, merged across every server it runs on
#[utoipa::path(
    get,
    path = "/api/services/{id}/logs",
    operation_id = "serviceLogs",
    params(IdParams),
    responses(
        (status = 200, description = "What the page streams, and the grant to stream it.", body = LogView),
    )
)]
async fn service_logs(
    State(state): State<AppState>,
    signed_in: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<LogView>, ApiError> {
    state
        .live
        .service_logs(signed_in.user.id, id)
        .await
        .map_err(ApiError::internal)?
        .map(Json)
        .ok_or_else(|| ApiError::not_found("service"))
}

/// The containers a service's logs page streams now
#[utoipa::path(
    get,
    path = "/api/services/{id}/logs/containers",
    operation_id = "serviceLogContainers",
    params(IdParams),
    responses(
        (status = 200, description = "The containers its view would name if read now.", body = LogContainers),
    )
)]
async fn service_log_containers(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<LogContainers>, ApiError> {
    state
        .live
        .service_log_containers(id)
        .await
        .map_err(ApiError::internal)?
        .map(|ids| Json(LogContainers { ids }))
        .ok_or_else(|| ApiError::not_found("service"))
}

/// One container's logs
#[utoipa::path(
    get,
    path = "/api/placements/{id}/logs",
    operation_id = "placementLogs",
    params(IdParams),
    responses(
        (status = 200, description = "What the page streams, and the grant to stream it.", body = PlacementLogView),
    )
)]
async fn placement_logs(
    State(state): State<AppState>,
    signed_in: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<PlacementLogView>, ApiError> {
    state
        .live
        .placement_logs(signed_in.user.id, id)
        .await
        .map_err(ApiError::internal)?
        .map(Json)
        .ok_or_else(|| ApiError::not_found("container"))
}

/// Every service's requests at once
#[utoipa::path(
    get,
    path = "/api/traffic",
    operation_id = "fleetTraffic",
    responses(
        (status = 200, description = "What the page streams, and the grant to stream it.", body = TrafficView),
    )
)]
async fn fleet_traffic(
    State(state): State<AppState>,
    signed_in: SignedIn,
) -> Result<Json<TrafficView>, ApiError> {
    state
        .live
        .fleet_traffic(signed_in.user.id)
        .await
        .map(Json)
        .map_err(ApiError::internal)
}
