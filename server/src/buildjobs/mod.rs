//! A builder runs up to its `build_concurrency` builds at once, and says which with each claim.

mod claim;
mod finish;
mod log;
mod prune;
mod source;
mod sweep;

use std::borrow::Cow;
use std::net::Ipv4Addr;
use uuid::Uuid;

use axum::Router;
use axum::body::{Body, to_bytes};
use axum::extract::FromRequestParts;
use axum::http::StatusCode;
use axum::http::request::Parts;
use axum::response::{IntoResponse, Response};
use axum::routing::{get, post};
use meridian_proto::build::{CLAIM_PATH, PRUNE_PATH, PRUNED_PATH};
use meridian_proto::node::REGISTRY_PORT;
use serde::de::DeserializeOwned;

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

pub fn image_ref(builder: Ipv4Addr, project: Uuid, service: Uuid, deployment: Uuid) -> String {
    format!(
        "{builder}:{REGISTRY_PORT}/{}:{}",
        repository(project, service),
        tag(deployment)
    )
}

/// A built image at its builder's current address; any other image as it is.
pub fn pull_from(image: &str, builder: Ipv4Addr) -> String {
    let Some((host, rest)) = image.split_once('/') else {
        return image.to_owned();
    };
    let ours = host.rsplit_once(':').is_some_and(|(ip, port)| {
        ip.parse::<Ipv4Addr>().is_ok() && port == REGISTRY_PORT.to_string()
    });
    if ours {
        format!("{builder}:{REGISTRY_PORT}/{rest}")
    } else {
        image.to_owned()
    }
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

async fn read_json<T: DeserializeOwned>(body: Body, max: usize) -> Result<T, Response> {
    let unreadable = || refuse(StatusCode::BAD_REQUEST, "The request couldn't be read.");
    let body = to_bytes(body, max).await.map_err(|_| unreadable())?;
    serde_json::from_slice(&body).map_err(|_| unreadable())
}

/// 401 without the agent token, 403 for any other server.
struct Builder {
    server: Server,
    address: Ipv4Addr,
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
        let address = server.private_address().unwrap_or(Ipv4Addr::LOCALHOST);
        Ok(Self { server, address })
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
