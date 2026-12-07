mod ingest;
mod levels;
mod resolve;
mod rows;

use std::sync::Arc;

use axum::Router;
use axum::extract::Extension;
use axum::routing::post;
use meridian_proto::agent::telemetry::TELEMETRY_PATH;

use crate::api::AppState;

pub fn routes() -> Router<AppState> {
    Router::new()
        .route(TELEMETRY_PATH, post(ingest::receive))
        .layer(Extension(Arc::new(ingest::Ingest::default())))
}
