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
//! - `GET /api/services/{id}/variables` (getServiceVariables), `PUT`
//!   (putServiceVariables)
//! - `GET /api/services/{id}/deployments` (listServiceDeployments)
//! - `GET /api/deployments/{id}/build-log` (getBuildLog)

pub mod convert;
mod deploy;
mod draft;
mod history;
mod service;
mod variables;

use axum::http::StatusCode;
use meridian_proto::runtime::report;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::{ApiError, AppState};
use crate::deployments::{self, DeployError, Head, Status};
use crate::githost::GitError;
use crate::placement;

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
        .routes(routes!(history::list_service_deployments))
        .routes(routes!(deploy::set_service_auto_deploy))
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
            "This deployment has no image to roll back to: it never built one, or the image was cleaned up.",
        ),
        DeployError::NotCancellable => {
            conflict("Only a queued or building deployment can be cancelled.")
        }
        DeployError::NotRetryable => conflict(
            "Only a failed or cancelled build of the service's repository, with nothing newer on its way or live, can be retried.",
        ),
        DeployError::NotRepository => {
            conflict("This service runs an image: it has no commits to build.")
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
async fn head(state: &AppState, repo: &str, branch: &str) -> Result<Head, GitError> {
    let commit = state.git.head(repo, branch).await?;
    Ok(Head {
        sha: commit.sha,
        message: commit.message,
    })
}

/// After a deployment was made: for one that is deploying, a service with a
/// volume and nowhere to run is pinned to a node (see `placement::place`),
/// then pages refresh. The deployment is made whatever placing does: with no
/// node, or a failure, it waits, and the sweep or the next deployment
/// places it.
async fn deployed(state: &AppState, d: &deployments::Deployment) {
    if d.status == Status::Deploying
        && let Err(err) = placement::place(&state.store, d.service_id).await
    {
        tracing::warn!(
            service = d.service_id,
            error = report(&err),
            "place a service"
        );
    }
    state.changed();
}
