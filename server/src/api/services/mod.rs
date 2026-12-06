//! Services, their variables and deployments.
//!
//! - `POST /api/projects/{id}/services` (createService)
//! - `GET /api/services/{id}` (getService), `DELETE` (deleteService)
//! - `PATCH /api/services/{id}/draft` (updateServiceDraft), `DELETE`
//!   (discardServiceDraft)
//! - `POST /api/services/{id}/apply` (applyService), `POST .../redeploy`
//!   (redeployService), `POST /api/deployments/{id}/rollback`
//!   (rollbackDeployment): past `Auth::deploys`, 429 "Too many deploys; try
//!   again in a minute."
//! - `POST /api/deployments/{id}/cancel` (cancelDeployment)
//! - `POST /api/services/{id}/auto-deploy` (setServiceAutoDeploy)
//! - `PUT /api/services/{id}/nodes` (putServiceNodes)
//! - `GET /api/services/{id}/variables` (getServiceVariables), `PUT`
//!   (putServiceVariables)
//! - `PUT /api/services/{id}/registry` (putServiceRegistry), `DELETE`
//!   (deleteServiceRegistry)
//! - `GET /api/services/{id}/deployments` (listServiceDeployments)
//! - `GET /api/deployments/{id}/build-log` (getBuildLog)

pub mod convert;
mod deploy;
mod draft;
mod history;
mod nodes;
mod registry;
mod service;
mod variables;

use axum::http::StatusCode;
use meridian_proto::node::RegistryAuth;
use meridian_proto::runtime::report;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;
use uuid::Uuid;

use super::{ApiError, AppState};
use crate::deployments::{self, DeployError, Head, Kind, Request, Status};
use crate::githost::GitError;
use crate::placement;
use crate::registry::{self as registries, RegistryError, RegistryErrorKind};
use crate::service::{CredentialsError, Source, credentials};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(service::create_service))
        .routes(routes!(service::get_service, service::delete_service))
        .routes(routes!(
            draft::update_service_draft,
            draft::discard_service_draft
        ))
        .routes(routes!(deploy::apply_service))
        .routes(routes!(deploy::redeploy_service))
        .routes(routes!(deploy::deploy_latest_service))
        .routes(routes!(
            variables::get_service_variables,
            variables::put_service_variables
        ))
        .routes(routes!(
            registry::put_service_registry,
            registry::delete_service_registry
        ))
        .routes(routes!(history::list_service_deployments))
        .routes(routes!(deploy::set_service_auto_deploy))
        .routes(routes!(nodes::put_service_nodes))
        .routes(routes!(deploy::rollback_deployment))
        .routes(routes!(deploy::cancel_deployment))
        .routes(routes!(deploy::retry_deployment))
        .routes(routes!(history::get_build_log))
}

pub(super) const MSG_NO_VAULT: &str =
    "Variables need MERIDIAN_SECRETS_KEY: set it in Meridian's environment and restart.";
/// What a project's or service's name must be.
pub(super) const MSG_BAD_NAME: &str =
    "use lower case letters, digits and dashes, starting with a letter, at most 31";

/// A deployment that couldn't be made, as the API answers it: 404 for no
/// such `kind`, 409 for the ones a person can act on, else 500.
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
        DeployError::NoVault => conflict(MSG_NO_VAULT),
        DeployError::SourceChanged => conflict("The source changed; try again."),
        other => ApiError::internal(other),
    }
}

/// A unique index refusing a duplicate name.
pub(super) fn is_unique(err: &sqlx::Error) -> bool {
    matches!(err, sqlx::Error::Database(db) if db.is_unique_violation())
}

/// A foreign key refusing a row whose parent is gone.
fn is_foreign_key(err: &sqlx::Error) -> bool {
    matches!(err, sqlx::Error::Database(db) if db.is_foreign_key_violation())
}

/// The newest commit of a repository service's branch, and its message.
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

/// What a deployment runs: a branch head to build, or an image pinned to
/// the digest its tag names.
enum Target {
    Commit(Head),
    Image(String),
}

impl Target {
    /// A request to deploy this, made by `actor`.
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

    /// Whether `d` runs this already.
    fn runs(&self, d: &deployments::Deployment) -> bool {
        match self {
            Self::Commit(head) => d.commit_sha.as_deref() == Some(head.sha.as_str()),
            Self::Image(image) => d.image.as_deref() == Some(image.as_str()),
        }
    }
}

/// A registry that couldn't say which image a tag names, as the API
/// answers it: 409 for an image that isn't there or credentials it
/// refused, which a person can fix, else 503.
fn registry_failure(err: RegistryError) -> ApiError {
    match err.kind {
        RegistryErrorKind::NotFound | RegistryErrorKind::Denied => {
            ApiError::message(StatusCode::CONFLICT, err.message)
        }
        RegistryErrorKind::Other => ApiError::unavailable(err.message),
    }
}

/// `image` pinned to the digest its tag names now, signed in with `auth`.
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

/// For an image `source` of service `id`: its image pinned to the digest
/// its tag names now, signed in with the service's registry credentials
/// when they are for its registry (see `deployments::Request::image`).
/// Empty for a repository source.
async fn pin(state: &AppState, id: Uuid, source: &Source) -> Result<Option<String>, ApiError> {
    let Some(image) = source.image() else {
        return Ok(None);
    };
    let auth = credentials(state.store.read(), state.vault.as_ref(), id, image)
        .await
        .map_err(|err| match err {
            CredentialsError::NoVault(_) => ApiError::message(StatusCode::CONFLICT, MSG_NO_VAULT),
            err => ApiError::internal(err),
        })?;
    pin_with(state, image, auth.as_ref()).await.map(Some)
}

/// After a deployment was made: for one that is deploying, a service that
/// has nowhere to run (its first deploy) is placed on a node (see
/// `placement::place`), then pages refresh. The
/// deployment is made whatever placing does: with no node, or a failure, it
/// waits, and the sweep or the next deployment places it.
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
    state.changed();
}
