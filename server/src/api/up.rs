//! `GET /up`, the health check the installer, Docker and load balancers
//! poll: 200 "ok" once the database answers and the web server is ready,
//! else 503 "starting".

use axum::extract::State;
use axum::http::{StatusCode, header};
use axum::response::{IntoResponse, Response};
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::state::AppState;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new().routes(routes!(get_up))
}

/// Health check
#[utoipa::path(
    get,
    path = "/up",
    operation_id = "getUp",
    responses(
        (status = 200, description = "The database answers and the web server is ready.", body = String, content_type = "text/plain"),
        (status = 503, description = "Not ready yet.", body = String, content_type = "text/plain"),
    )
)]
async fn get_up(State(state): State<AppState>) -> Response {
    let (status, body) = if state.store.ping().await.is_ok() && state.web.ready() {
        (StatusCode::OK, "ok")
    } else {
        (StatusCode::SERVICE_UNAVAILABLE, "starting")
    };
    (status, [(header::CONTENT_TYPE, "text/plain")], body).into_response()
}
