//! Owned by server-obs: agents' telemetry. `POST /agent/telemetry` takes a
//! batch of host and container metrics, logs or HTTP requests while history
//! is connected and writes it to ClickHouse; [`BuildLogs`] ships builds' log
//! lines there too, batched.
//!
//! Interface others use: [`BuildLogs::append`], called by build jobs (owned
//! by server-deploy) with each chunk of a build's log.
//!
//! Routes: `POST /agent/telemetry` in [`routes`], outside
//! `openapi.yaml`. Background: the build-log shipper, in [`spawn`].

mod buildlogs;
mod ingest;
mod levels;
mod limit;
mod resolve;
mod rows;

use std::sync::Arc;

use axum::Router;
use axum::extract::Extension;
use axum::routing::post;
use meridian_proto::agent::telemetry::TELEMETRY_PATH;

pub use self::buildlogs::BuildLogs;
use crate::api::AppState;
use crate::tasks::Tasks;

/// `POST /agent/telemetry`, with what it keeps between requests.
pub fn routes() -> Router<AppState> {
    Router::new()
        .route(TELEMETRY_PATH, post(ingest::receive))
        .layer(Extension(Arc::new(ingest::Ingest::default())))
}

/// Runs the build-log shipper in the "telemetry" group.
pub fn spawn(state: &AppState, tasks: &mut Tasks) {
    let group = tasks.group("telemetry");
    let logs = state.build_logs.clone();
    let store = state.store.clone();
    let cancel = group.token();
    group.spawn(async move { logs.run(store, cancel).await });
}
