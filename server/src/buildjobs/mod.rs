//! A builder runs one build at a time, so claiming another lets go of the ones it still holds.

mod claim;
mod finish;
mod log;
mod prune;
mod source;
mod sweep;

use std::borrow::Cow;
use uuid::Uuid;

use axum::Router;
use axum::extract::FromRequestParts;
use axum::http::StatusCode;
use axum::http::request::Parts;
use axum::response::{IntoResponse, Response};
use axum::routing::{get, post};
use meridian_proto::build::{CLAIM_PATH, PRUNE_PATH, PRUNED_PATH};
use meridian_proto::node::REGISTRY_PORT;

use crate::api::AppState;
use crate::api::error::{ApiError, error_body};
use crate::deployments::{self, Deployment};
use crate::join;
use crate::servers::{Role, Server};

pub use self::sweep::{SWEEP_EVERY, fail_quiet_builds, requeue_stale};

pub fn routes() -> Router<AppState> {
    Router::new()
        .route(CLAIM_PATH, post(claim::claim))
        .route("/agent/builds/{id}/source", get(source::source))
        .route("/agent/builds/{id}/log", post(log::log))
        .route("/agent/builds/{id}/finish", post(finish::finish))
        .route(PRUNE_PATH, post(prune::prune))
        .route(PRUNED_PATH, post(prune::pruned))
}

/// The builder's registry, which Tailscale Serve serves with its own certificate at its tailnet name.
pub fn image_ref(
    builder_tailnet_name: &str,
    project: Uuid,
    service: Uuid,
    deployment: Uuid,
) -> String {
    format!(
        "{builder_tailnet_name}:{REGISTRY_PORT}/{}:{}",
        repository(project, service),
        tag(deployment)
    )
}

fn repository(project: Uuid, service: Uuid) -> String {
    format!("{project}-{service}")
}

fn tag(deployment: Uuid) -> String {
    format!("d{deployment}")
}

/// Postgres text can't hold NUL, so each becomes U+FFFD.
fn without_nul(text: Cow<'_, str>) -> Cow<'_, str> {
    if text.contains('\0') {
        Cow::Owned(text.replace('\0', "\u{FFFD}"))
    } else {
        text
    }
}

fn refuse(status: StatusCode, message: &str) -> Response {
    error_body(status, message)
}

/// 401 without the agent token, 403 for any other server.
struct Builder {
    server: Server,
    tailnet_name: String,
}

impl FromRequestParts<AppState> for Builder {
    type Rejection = Response;

    async fn from_request_parts(parts: &mut Parts, state: &AppState) -> Result<Self, Response> {
        let server = match join::server_for(&parts.headers, &state.store).await {
            Ok(Some(server)) => server,
            Ok(None) => return Err(StatusCode::UNAUTHORIZED.into_response()),
            Err(err) => return Err(ApiError::internal(err).into_response()),
        };
        if !server.has_role(Role::Builder) {
            return Err(refuse(
                StatusCode::FORBIDDEN,
                "This server isn't a builder.",
            ));
        }
        match server.tailnet_name.clone() {
            Some(tailnet_name) => Ok(Self {
                server,
                tailnet_name,
            }),
            None => Err(refuse(
                StatusCode::CONFLICT,
                "This builder hasn't said its tailnet name yet.",
            )),
        }
    }
}

/// 404 unless this builder claimed it.
async fn claimed(state: &AppState, builder: &Builder, id: &str) -> Result<Deployment, Response> {
    let no_such = || refuse(StatusCode::NOT_FOUND, "No such build.");
    let id: Uuid = id.parse().map_err(|_| no_such())?;
    match deployments::get(state.store.read(), id).await {
        Ok(Some(d)) if d.builder_id == Some(builder.server.id) => Ok(d),
        Ok(_) => Err(no_such()),
        Err(err) => Err(ApiError::internal(err).into_response()),
    }
}
