//! A handler's doc comment becomes its summary in `openapi.yaml`.

pub mod board;
pub mod cloudflare;
pub mod database;
pub mod domains;
pub mod error;
pub mod extract;
pub mod gate;
pub mod github;
pub mod history;
pub mod jointokens;
pub mod jump;
pub mod logs;
pub mod model;
pub mod projects;
pub mod query;
pub mod servers;
pub mod services;
pub mod session;
pub mod settings;
pub mod state;
pub mod up;
pub mod worldmap;

use axum::Router;
use axum::extract::{Request, State};
use axum::http::StatusCode;
use axum::middleware::{from_fn, from_fn_with_state};
use axum::response::{IntoResponse, Response};
use utoipa::OpenApi as _;
use utoipa::openapi::{InfoBuilder, OpenApi};
use utoipa_axum::router::OpenApiRouter;

pub use self::error::ApiError;
use self::extract::{JsonBody, Path, Query, SignedIn};
pub use self::state::AppState;
use crate::{buildjobs, desired, ingest, join, live, telemetry, web};

pub fn documented() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .merge(up::routes())
        .merge(session::routes())
        .merge(settings::routes())
        .merge(jump::routes())
        .merge(board::routes())
        .merge(worldmap::routes())
        .merge(servers::routes())
        .merge(jointokens::routes())
        .merge(logs::routes())
        .merge(history::routes())
        .merge(database::routes())
        .merge(github::routes())
        .merge(projects::routes())
        .merge(services::routes())
        .merge(domains::routes())
        .merge(cloudflare::routes())
        .merge(query::routes())
}

pub fn undocumented() -> Router<AppState> {
    Router::new()
        .merge(live::routes())
        .merge(ingest::routes())
        .merge(join::routes())
        .merge(desired::routes())
        .merge(buildjobs::routes())
        .merge(telemetry::routes())
        .merge(crate::github::routes())
}

pub fn openapi() -> OpenApi {
    let (_, mut doc) = documented().split_for_parts();
    doc.merge(model::ModelDoc::openapi());
    doc.info = InfoBuilder::new().title("Meridian").version("1").build();
    doc
}

pub fn router(state: &AppState) -> Router {
    let (documented, _) = documented().split_for_parts();
    let app = documented
        .merge(undocumented())
        // Both after every route is in: they apply to the routes so far.
        .method_not_allowed_fallback(wrong_method)
        .fallback(unrouted)
        .layer(from_fn(error::log_failures))
        .layer(from_fn_with_state(state.clone(), gate::authenticate))
        .with_state(state.clone());
    crate::middleware::layer(app, state)
}

/// 405 for the agents' routes; elsewhere the same as an unknown path.
async fn wrong_method(state: State<AppState>, request: Request) -> Response {
    if request.uri().path().starts_with("/agent/") {
        ApiError::message(StatusCode::METHOD_NOT_ALLOWED, error::MSG_WRONG_METHOD).into_response()
    } else {
        unrouted(state, request).await
    }
}

async fn unrouted(state: State<AppState>, request: Request) -> Response {
    if request.uri().path().starts_with("/api/") {
        ApiError::NotFound.into_response()
    } else {
        web::serve(state, request).await
    }
}
