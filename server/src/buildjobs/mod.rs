//! Build jobs: the control plane's side of building. A builder's
//! `meridian-builder` claims the oldest queued deployment, fetches its source through
//! Meridian, streams its log, and says how it ended; then the image deploys.
//! The paths and bodies are `meridian_proto::build`'s.
//!
//! At start, builds claimed before a restart and never heard from go back to
//! the queue; while Meridian runs, a build whose builder goes quiet fails.
//! Both run in the scheduler ([`requeue_stale`], [`fail_quiet_builds`]). A
//! builder runs one build at a time, so when it claims another, the builds
//! it still holds go back to the queue, or fail once they have a log.
//! Between builds, a builder asks which images its registry may let go of
//! (`prune`).
//!
//! Routes: the six in [`routes`], outside `openapi.yaml`.

mod claim;
mod finish;
mod log;
mod prune;
mod source;
mod sweep;

use std::borrow::Cow;

use axum::Router;
use axum::extract::FromRequestParts;
use axum::http::StatusCode;
use axum::http::request::Parts;
use axum::response::{IntoResponse, Response};
use axum::routing::{get, post};
use meridian_proto::build::{CLAIM_PATH, PRUNE_PATH, PRUNED_PATH};

use crate::api::AppState;
use crate::api::error::{ApiError, error_body};
use crate::deployments::{self, Deployment};
use crate::join;
use crate::servers::{Role, Server};

pub use self::sweep::{SWEEP_EVERY, fail_quiet_builds, requeue_stale};

/// Where a builder's registry listens on the mesh.
pub const REGISTRY_PORT: u16 = 5000;

/// `/agent/builds/*`.
pub fn routes() -> Router<AppState> {
    Router::new()
        .route(CLAIM_PATH, post(claim::claim))
        .route("/agent/builds/{id}/source", get(source::source))
        .route("/agent/builds/{id}/log", post(log::log))
        .route("/agent/builds/{id}/finish", post(finish::finish))
        .route(PRUNE_PATH, post(prune::prune))
        .route(PRUNED_PATH, post(prune::pruned))
}

/// Where a builder pushes a deployment's image: its registry on the mesh,
/// named for the project and service, tagged with the deployment.
pub fn image_ref(builder_mesh_index: i64, project: i64, service: i64, deployment: i64) -> String {
    format!(
        "{}:{REGISTRY_PORT}/{}:{}",
        join::address(builder_mesh_index),
        repository(project, service),
        tag(deployment)
    )
}

/// A service's repository in a builder's registry.
fn repository(project: i64, service: i64) -> String {
    format!("{project}-{service}")
}

/// A deployment's tag in its service's repository.
fn tag(deployment: i64) -> String {
    format!("d{deployment}")
}

/// `text` with each NUL, which Postgres text can't hold, made U+FFFD; invalid
/// UTF-8 already is.
fn without_nul(text: Cow<'_, str>) -> Cow<'_, str> {
    if text.contains('\0') {
        Cow::Owned(text.replace('\0', "\u{FFFD}"))
    } else {
        text
    }
}

/// `{"error": message}` with `status`, as builders read refusals.
fn refuse(status: StatusCode, message: &str) -> Response {
    error_body(status, message)
}

/// The live server with the builder role whose agent token the request
/// carries: 401 without it, 403 for any other server.
struct Builder {
    server: Server,
    /// Its place on the mesh, which its registry's address comes from.
    mesh_index: i64,
}

impl FromRequestParts<AppState> for Builder {
    type Rejection = Response;

    async fn from_request_parts(parts: &mut Parts, state: &AppState) -> Result<Self, Response> {
        let server = match join::server_for(&parts.headers, &state.store).await {
            Ok(Some(server)) => server,
            Ok(None) => return Err(StatusCode::UNAUTHORIZED.into_response()),
            Err(err) => return Err(ApiError::internal(err).into_response()),
        };
        match server.mesh_index {
            Some(mesh_index) if server.has_role(Role::Builder) => Ok(Self { server, mesh_index }),
            _ => Err(refuse(
                StatusCode::FORBIDDEN,
                "This server isn't a builder.",
            )),
        }
    }
}

/// The build in the path: 404 unless this builder claimed it.
async fn claimed(state: &AppState, builder: &Builder, id: &str) -> Result<Deployment, Response> {
    let no_such = || refuse(StatusCode::NOT_FOUND, "No such build.");
    let id: i64 = id.parse().map_err(|_| no_such())?;
    match deployments::get(state.store.read(), id).await {
        Ok(Some(d)) if d.builder_id == Some(builder.server.id) => Ok(d),
        Ok(_) => Err(no_such()),
        Err(err) => Err(ApiError::internal(err).into_response()),
    }
}
