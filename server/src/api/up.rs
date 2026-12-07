use axum::Router;
use axum::extract::State;
use axum::http::{StatusCode, header};
use axum::response::{IntoResponse, Response};
use axum::routing::get;

use super::state::AppState;

pub fn routes() -> Router<AppState> {
    Router::new().route("/up", get(get_up))
}

/// Health check
async fn get_up(State(state): State<AppState>) -> Response {
    let (status, body) = if state.store.ping().await.is_ok() {
        (StatusCode::OK, "ok")
    } else {
        (StatusCode::SERVICE_UNAVAILABLE, "starting")
    };
    (status, [(header::CONTENT_TYPE, "text/plain")], body).into_response()
}
