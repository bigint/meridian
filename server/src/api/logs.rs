use axum::Json;
use axum::Router;
use axum::extract::State;
use axum::routing::get;

use super::model::{IdParams, LogContainers, LogView, PlacementLogView, TrafficView};
use super::{ApiError, AppState, Path, SignedIn};

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/services/{id}/logs", get(service_logs))
        .route(
            "/api/services/{id}/logs/containers",
            get(service_log_containers),
        )
        .route("/api/placements/{id}/logs", get(placement_logs))
        .route("/api/traffic", get(fleet_traffic))
}

/// A service's logs, merged across every server it runs on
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
