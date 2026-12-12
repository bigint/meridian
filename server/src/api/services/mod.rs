pub mod convert;
mod deploy;
mod draft;
mod history;
mod nodes;
mod project;
mod registry;
pub(super) mod service;
mod variables;
pub(crate) mod volume;

use axum::Router;
use axum::http::StatusCode;
use axum::routing::{get, patch, post, put};
use meridian_proto::node::RegistryAuth;
use meridian_proto::runtime::report;
use uuid::Uuid;

use super::{ApiError, AppState};
use crate::deployments::{self, DeployError, Head, Kind, Request, Status};
use crate::githost::GitError;
use crate::placement;
use crate::registry::{self as registries, RegistryError, RegistryErrorKind};
use crate::service::{Source, credentials};

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/projects/{id}/services", post(service::create_service))
        .route(
            "/api/services/{id}",
            get(service::get_service).delete(service::delete_service),
        )
        .route(
            "/api/services/{id}/draft",
            patch(draft::update_service_draft).delete(draft::discard_service_draft),
        )
        .route("/api/services/{id}/apply", post(deploy::apply_service))
        .route(
            "/api/services/{id}/redeploy",
            post(deploy::redeploy_service),
        )
        .route(
            "/api/services/{id}/deploy-latest",
            post(deploy::deploy_latest_service),
        )
        .route(
            "/api/services/{id}/variables",
            get(variables::get_service_variables).put(variables::put_service_variables),
        )
        .route(
            "/api/services/{id}/registry",
            put(registry::put_service_registry).delete(registry::delete_service_registry),
        )
        .route(
            "/api/services/{id}/deployments",
            get(history::list_service_deployments),
        )
        .route(
            "/api/services/{id}/auto-deploy",
            post(deploy::set_service_auto_deploy),
        )
        .route("/api/services/{id}/nodes", put(nodes::put_service_nodes))
        .route(
            "/api/services/{id}/project",
            put(project::put_service_project),
        )
        .route(
            "/api/services/{id}/volume",
            put(volume::put_service_volume).delete(volume::delete_service_volume),
        )
        .route(
            "/api/deployments/{id}/rollback",
            post(deploy::rollback_deployment),
        )
        .route(
            "/api/deployments/{id}/cancel",
            post(deploy::cancel_deployment),
        )
        .route(
            "/api/deployments/{id}/retry",
            post(deploy::retry_deployment),
        )
        .route(
            "/api/deployments/{id}/build-log",
            get(history::get_build_log),
        )
}

pub(super) const MSG_BAD_NAME: &str =
    "use lower case letters, digits and dashes, starting with a letter, at most 31";

fn deploy_error(err: DeployError, kind: &str) -> ApiError {
    let conflict = |message| ApiError::message(StatusCode::CONFLICT, message);
    match err {
        DeployError::NotFound => ApiError::not_found(kind),
        DeployError::NothingToApply => conflict("There are no changes to deploy."),
        DeployError::NoImage => conflict(
            "This deployment has no image to roll back to: it never went live, or the image was cleaned up.",
        ),
        DeployError::NotCancellable => {
            conflict("Only a queued or building deployment can be cancelled.")
        }
        DeployError::NotRetryable => conflict(
            "Only a failed or cancelled build of the service's repository and branch, with nothing newer on its way or live, can be retried.",
        ),
        DeployError::NotRepository => {
            conflict("This service runs an image: it has no commits to build.")
        }
        DeployError::NotImage => {
            conflict("This service is built from a repository: it has no image to pull.")
        }
        DeployError::SourceChanged => conflict("The source changed; try again."),
        other => ApiError::internal(other),
    }
}

pub(super) fn is_unique(err: &sqlx::Error) -> bool {
    matches!(err, sqlx::Error::Database(db) if db.is_unique_violation())
}

fn is_foreign_key(err: &sqlx::Error) -> bool {
    matches!(err, sqlx::Error::Database(db) if db.is_foreign_key_violation())
}

async fn head(state: &AppState, source: &Source) -> Result<Head, GitError> {
    let Some((repo, branch)) = source.branch() else {
        return Err(GitError::no_branch());
    };
    let commit = state.git.head(repo, branch).await?;
    Ok(Head {
        sha: commit.sha,
        message: Some(commit.message),
    })
}

enum Target {
    Commit(Head),
    Image(String),
}

impl Target {
    fn request(&self, service_id: Uuid, kind: Kind, actor: Uuid) -> Request<'_> {
        let (sha, message, image) = match self {
            Self::Commit(head) => (Some(head.sha.as_str()), head.message.as_deref(), None),
            Self::Image(image) => (None, None, Some(image.as_str())),
        };
        Request {
            service_id,
            kind,
            sha,
            message,
            image,
            actor: Some(actor),
        }
    }

    fn runs(&self, d: &deployments::Deployment) -> bool {
        match self {
            Self::Commit(head) => d.commit_sha.as_deref() == Some(head.sha.as_str()),
            Self::Image(image) => d.image.as_deref() == Some(image.as_str()),
        }
    }
}

fn registry_failure(err: RegistryError) -> ApiError {
    match err.kind {
        RegistryErrorKind::NotFound | RegistryErrorKind::Denied => {
            ApiError::message(StatusCode::CONFLICT, err.message)
        }
        RegistryErrorKind::Other => ApiError::unavailable(err.message),
    }
}

async fn pin_with(
    state: &AppState,
    image: &str,
    auth: Option<&RegistryAuth>,
) -> Result<String, ApiError> {
    registries::pin(&state.http, image, auth)
        .await
        .map_err(|err| {
            tracing::warn!(image, error = %err, "pin an image");
            registry_failure(err)
        })
}

/// Credentials go only when they are for the image's registry; empty for a repository source.
async fn pin(state: &AppState, id: Uuid, source: &Source) -> Result<Option<String>, ApiError> {
    let Some(image) = source.image() else {
        return Ok(None);
    };
    let auth = credentials(state.store.read(), &state.vault, id, image)
        .await
        .map_err(ApiError::internal)?;
    pin_with(state, image, auth.as_ref()).await.map(Some)
}

/// The deployment stands whatever placing does: with no node it waits for the sweep or next deployment.
async fn deployed(state: &AppState, d: &deployments::Deployment) {
    if d.status == Status::Deploying
        && let Err(err) = placement::place(&state.store, d.service_id).await
    {
        tracing::warn!(
            service = %d.service_id,
            error = report(&err),
            "place a service"
        );
    }
    state.changed(state.deployment_topics(d.id, d.service_id));
}
