//! Owned by server-obs: the logs and traffic pages' JSON. The live hub
//! (server-live, `live::Hub`) builds each view: the containers the page
//! merges, their labels and tones, the names the proxy's request lines are read
//! with, and the grant the page's `/live` stream opens with. The grant's
//! subject is exactly what the page shows:
//!
//! - `["logs", "<placement id>", …]`: the service's, placement's or
//!   project's containers, in decimal.
//! - `["traffic", "fleet"]`: every server's proxy.
//!
//! - `GET /api/services/{id}/logs` (serviceLogs)
//! - `GET /api/services/{id}/logs/containers` (serviceLogContainers)
//! - `GET /api/placements/{id}/logs` (placementLogs)
//! - `GET /api/projects/{id}/logs` (projectLogs)
//! - `GET /api/projects/{id}/logs/containers` (projectLogContainers)
//! - `GET /api/traffic` (fleetTraffic)

use axum::Json;
use axum::extract::State;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{ErrorBody, IdParams, LogContainers, LogView};
use super::{ApiError, AppState, Path, SignedIn};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(service_logs))
        .routes(routes!(service_log_containers))
        .routes(routes!(placement_logs))
        .routes(routes!(project_logs))
        .routes(routes!(project_log_containers))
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
        (status = 404, description = "No such service.", body = ErrorBody),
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
        (status = 404, description = "No such service.", body = ErrorBody),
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
        (status = 200, description = "What the page streams, and the grant to stream it.", body = LogView),
        (status = 404, description = "No such container.", body = ErrorBody),
    )
)]
async fn placement_logs(
    State(state): State<AppState>,
    signed_in: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<LogView>, ApiError> {
    state
        .live
        .placement_logs(signed_in.user.id, id)
        .await
        .map_err(ApiError::internal)?
        .map(Json)
        .ok_or_else(|| ApiError::not_found("container"))
}

/// A project's logs, merged across every running container of its services
#[utoipa::path(
    get,
    path = "/api/projects/{id}/logs",
    operation_id = "projectLogs",
    params(IdParams),
    responses(
        (status = 200, description = "What the page streams, and the grant to stream it.", body = LogView),
        (status = 404, description = "No such project.", body = ErrorBody),
    )
)]
async fn project_logs(
    State(state): State<AppState>,
    signed_in: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<LogView>, ApiError> {
    state
        .live
        .project_logs(signed_in.user.id, id)
        .await
        .map_err(ApiError::internal)?
        .map(Json)
        .ok_or_else(|| ApiError::not_found("project"))
}

/// The containers a project's logs page streams now
#[utoipa::path(
    get,
    path = "/api/projects/{id}/logs/containers",
    operation_id = "projectLogContainers",
    params(IdParams),
    responses(
        (status = 200, description = "The containers its view would name if read now.", body = LogContainers),
        (status = 404, description = "No such project.", body = ErrorBody),
    )
)]
async fn project_log_containers(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<LogContainers>, ApiError> {
    state
        .live
        .project_log_containers(id)
        .await
        .map_err(ApiError::internal)?
        .map(|ids| Json(LogContainers { ids }))
        .ok_or_else(|| ApiError::not_found("project"))
}

/// Every service's requests at once
#[utoipa::path(
    get,
    path = "/api/traffic",
    operation_id = "fleetTraffic",
    responses(
        (status = 200, description = "What the page streams, and the grant to stream it.", body = LogView),
    )
)]
async fn fleet_traffic(
    State(state): State<AppState>,
    signed_in: SignedIn,
) -> Result<Json<LogView>, ApiError> {
    state
        .live
        .fleet_traffic(signed_in.user.id)
        .await
        .map(Json)
        .map_err(ApiError::internal)
}
