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
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::{ApiError, AppState};
use crate::deployments::{self, DeployError, Head, Status};
use crate::githost::GitError;
use crate::placement::{self, PlacementError};
use crate::report::report;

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
        .routes(routes!(
            variables::get_service_variables,
            variables::put_service_variables
        ))
        .routes(routes!(history::list_service_deployments))
        .routes(routes!(deploy::set_service_auto_deploy))
        .routes(routes!(deploy::rollback_deployment))
        .routes(routes!(deploy::cancel_deployment))
        .routes(routes!(history::get_build_log))
}

pub(super) const MSG_NO_SERVICE: &str = "No such service.";
pub(super) const MSG_NO_DEPLOYMENT: &str = "No such deployment.";
pub(super) const MSG_NO_VAULT: &str = "The variables need MERIDIAN_SECRETS_KEY.";
/// What a project's or service's name must be.
pub(super) const MSG_BAD_NAME: &str =
    "use lower case letters, digits and dashes, starting with a letter, at most 31";

/// A deployment that couldn't be made, as the API answers it: 404 with
/// `not_found`, 409 for the ones a person can act on, else 500.
fn deploy_error(err: DeployError, not_found: &str) -> ApiError {
    let conflict = |message| ApiError::message(StatusCode::CONFLICT, message);
    match err {
        DeployError::NotFound => ApiError::message(StatusCode::NOT_FOUND, not_found),
        DeployError::NothingToApply => conflict("There are no changes to deploy."),
        DeployError::NoImage => conflict("This deployment has no image to roll back to."),
        DeployError::NotCancellable => {
            conflict("Only a queued or building deployment can be cancelled.")
        }
        DeployError::NoVault => conflict(MSG_NO_VAULT),
        other => ApiError::internal(other),
    }
}

/// A unique index refusing a duplicate name.
pub(super) fn is_unique(err: &sqlx::Error) -> bool {
    matches!(err, sqlx::Error::Database(db) if db.is_unique_violation())
}

/// The newest commit of a repository service's branch, and its message.
async fn head(state: &AppState, repo: &str, branch: &str) -> Result<Head, GitError> {
    let sha = state.git.head_sha(repo, branch).await?;
    let message = state
        .git
        .commits(repo, branch, 1)
        .await
        .ok()
        .and_then(|commits| commits.into_iter().next())
        .filter(|c| c.sha == sha)
        .map_or_default(|c| c.message);
    Ok(Head { sha, message })
}

/// After a deployment was made: one that is deploying is placed on a node,
/// then pages refresh. With no node it waits; the next deployment places
/// it.
async fn deployed(state: &AppState, d: &deployments::Deployment) -> Result<(), ApiError> {
    let placed = if d.status == Status::Deploying {
        placement::place(&state.store, d.service_id).await.map(drop)
    } else {
        Ok(())
    };
    state.changed();
    match placed {
        Ok(()) => Ok(()),
        Err(err @ PlacementError::NoNode) => {
            tracing::warn!(
                service = d.service_id,
                error = report(&err),
                "place a service"
            );
            Ok(())
        }
        Err(err) => Err(ApiError::internal(err)),
    }
}
