//! Deploying: applying staged changes, redeploying, rolling back,
//! cancelling, and pausing or resuming deploys on push.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};

use super::convert::{deployment_out, deployment_with_actor};
use super::{MSG_NO_DEPLOYMENT, MSG_NO_SERVICE, deploy_error, deployed, head};
use crate::api::model::{AutoDeployInput, Deployment, ErrorBody, IdParams};
use crate::api::{ApiError, AppState, ClientIp, JsonBody, Path, SignedIn};
use crate::auth::User;
use crate::deployments::{self, DeployError, Head, Kind, Request};
use crate::githost::GitError;
use crate::report::report;
use crate::service::{self, KIND_REPO};
use crate::store;

const MSG_TOO_MANY: &str = "Too many deploys; try again in a minute.";

/// 429 when this client has deployed too often in the last minute.
fn check_limit(state: &AppState, ip: &ClientIp) -> Result<(), ApiError> {
    if state.auth.deploys().allow(&ip.0) {
        Ok(())
    } else {
        Err(ApiError::message(
            StatusCode::TOO_MANY_REQUESTS,
            MSG_TOO_MANY,
        ))
    }
}

/// 201 with the deployment `user` just made.
fn made(d: &deployments::Deployment, user: &User) -> Response {
    let out = deployment_out(d, Some(user.display_name().to_owned()));
    (StatusCode::CREATED, Json(out)).into_response()
}

/// Deploy the staged changes; a build when they need one
#[utoipa::path(
    post,
    path = "/api/services/{id}/apply",
    operation_id = "applyService",
    params(IdParams),
    responses(
        (status = 201, description = "Deploying.", body = Deployment),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
        (status = 409, description = "Not now; the error says why.", body = ErrorBody),
        (status = 429, description = "Too many deploys; try again in a minute.", body = ErrorBody),
    )
)]
pub(super) async fn apply_service(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    ip: ClientIp,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Response, ApiError> {
    check_limit(&state, &ip)?;
    // A build reads the staged branch's head now: the last head may be
    // another branch's, or older than GitHub's.
    let mut conn = state.store.read().acquire().await?;
    let (source, build) = deployments::build_source(&mut conn, state.vault.as_ref(), id)
        .await
        .map_err(|err| deploy_error(err, MSG_NO_SERVICE))?;
    drop(conn);
    let head = if build {
        match head(&state, &source.repo, &source.branch).await {
            Ok(head) => Some(head),
            Err(err) => {
                tracing::warn!(service = id, error = %err, "read a branch head");
                return Err(ApiError::message(StatusCode::CONFLICT, err.message));
            }
        }
    } else {
        None
    };
    let d = deployments::apply(
        &state.store,
        state.vault.as_ref(),
        id,
        user.id,
        head.as_ref(),
        store::now(),
    )
    .await
    .map_err(|err| deploy_error(err, MSG_NO_SERVICE))?;
    deployed(&state, &d).await?;
    Ok(made(&d, &user))
}

/// Deploy the service again as it is set
#[utoipa::path(
    post,
    path = "/api/services/{id}/redeploy",
    operation_id = "redeployService",
    params(IdParams),
    responses(
        (status = 201, description = "Deploying.", body = Deployment),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
        (status = 409, description = "Not now; the error says why.", body = ErrorBody),
        (status = 429, description = "Too many deploys; try again in a minute.", body = ErrorBody),
    )
)]
pub(super) async fn redeploy_service(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    ip: ClientIp,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Response, ApiError> {
    check_limit(&state, &ip)?;
    if let Err(err) = know_head(&state, id).await {
        tracing::warn!(service = id, error = report(&err), "read a branch head");
    }
    let d = deployments::redeploy(
        &state.store,
        state.vault.as_ref(),
        id,
        user.id,
        store::now(),
    )
    .await
    .map_err(|err| deploy_error(err, MSG_NO_SERVICE))?;
    deployed(&state, &d).await?;
    Ok(made(&d, &user))
}

#[derive(Debug, thiserror::Error)]
enum KnowHeadError {
    #[error(transparent)]
    Git(#[from] GitError),
    #[error("record the branch head")]
    Store(#[from] sqlx::Error),
}

/// Makes sure a repository service has a last head to build: one read from
/// GitHub when Meridian has none yet, such as after a failed first read.
async fn know_head(state: &AppState, id: i64) -> Result<(), KnowHeadError> {
    let Some(svc) = service::get(state.store.read(), id).await? else {
        return Ok(());
    };
    let source = &svc.settings.source;
    if svc.last_head.is_some() || source.kind != KIND_REPO {
        return Ok(());
    }
    let head = head(state, &source.repo, &source.branch).await?;
    let mut tx = state.store.write().await?;
    service::set_head(&mut *tx, id, &head.sha, store::now()).await?;
    tx.commit().await?;
    Ok(())
}

/// Deploy this deployment's image, settings and variables again, and pause auto-deploy
#[utoipa::path(
    post,
    path = "/api/deployments/{id}/rollback",
    operation_id = "rollbackDeployment",
    params(IdParams),
    responses(
        (status = 201, description = "Deploying.", body = Deployment),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
        (status = 409, description = "Not now; the error says why.", body = ErrorBody),
        (status = 429, description = "Too many deploys; try again in a minute.", body = ErrorBody),
    )
)]
pub(super) async fn rollback_deployment(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    ip: ClientIp,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Response, ApiError> {
    check_limit(&state, &ip)?;
    let d = deployments::rollback(
        &state.store,
        state.vault.as_ref(),
        id,
        user.id,
        store::now(),
    )
    .await
    .map_err(|err| deploy_error(err, MSG_NO_DEPLOYMENT))?;
    deployed(&state, &d).await?;
    Ok(made(&d, &user))
}

/// Cancel a queued or building deployment
#[utoipa::path(
    post,
    path = "/api/deployments/{id}/cancel",
    operation_id = "cancelDeployment",
    params(IdParams),
    responses(
        (status = 200, description = "Cancelled.", body = Deployment),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
        (status = 409, description = "Not now; the error says why.", body = ErrorBody),
    )
)]
pub(super) async fn cancel_deployment(
    State(state): State<AppState>,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<Deployment>, ApiError> {
    let d = deployments::cancel(&state.store, id, store::now())
        .await
        .map_err(|err| deploy_error(err, MSG_NO_DEPLOYMENT))?;
    state.changed();
    Ok(Json(deployment_with_actor(state.store.read(), &d).await?))
}

/// Pause or resume deploying on push
#[utoipa::path(
    post,
    path = "/api/services/{id}/auto-deploy",
    operation_id = "setServiceAutoDeploy",
    params(IdParams),
    request_body = AutoDeployInput,
    responses(
        (status = 204, description = "Saved."),
        (status = 401, description = "Not signed in."),
        (status = 404, description = "Not found.", body = ErrorBody),
    )
)]
pub(super) async fn set_service_auto_deploy(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<AutoDeployInput>,
) -> Result<StatusCode, ApiError> {
    let not_found = || ApiError::message(StatusCode::NOT_FOUND, MSG_NO_SERVICE);
    let svc = service::get(state.store.read(), id)
        .await?
        .ok_or_else(not_found)?;
    let settings = &svc.settings;
    // Resuming a paused repository service also builds its branch's head,
    // if that isn't what runs, so the pushes made while paused deploy.
    let resumes = !input.paused
        && svc.auto_deploy_paused_at.is_some()
        && settings.auto_deploy
        && settings.source.kind == KIND_REPO;
    let catch_up_to = if resumes {
        let source = &settings.source;
        match head(&state, &source.repo, &source.branch).await {
            Ok(head) => Some(head),
            Err(err) => {
                tracing::warn!(service = svc.id, error = %err, "read a branch head");
                Some(Head {
                    sha: svc.last_head.clone().unwrap_or_default(),
                    message: String::new(),
                })
            }
        }
    } else {
        None
    };
    let now = store::now();
    let mut tx = state.store.write().await?;
    service::get(&mut *tx, id).await?.ok_or_else(not_found)?;
    if input.paused {
        service::pause_auto_deploy(&mut *tx, id, now).await?;
    } else {
        let at = now.unix_timestamp();
        sqlx::query!(
            "UPDATE services SET auto_deploy_paused_at = NULL, updated_at = ? WHERE id = ?",
            at,
            id
        )
        .execute(&mut *tx)
        .await?;
    }
    tx.commit().await?;
    if let Some(head) = catch_up_to.filter(|h| !h.sha.is_empty()) {
        catch_up(&state, id, &head, user.id).await?;
    }
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Queues a build of `head`, unless it is what the service runs. A service
/// that can't deploy, such as one whose variables need
/// `MERIDIAN_SECRETS_KEY`, stays as it is.
async fn catch_up(state: &AppState, id: i64, head: &Head, actor: i64) -> Result<(), ApiError> {
    let active = deployments::active(state.store.read(), id).await?;
    if active.as_ref().map_or("", |d| d.commit_sha.as_str()) == head.sha {
        return Ok(());
    }
    let request = Request {
        service_id: id,
        kind: Kind::Manual,
        sha: &head.sha,
        message: &head.message,
        actor: Some(actor),
    };
    match deployments::queue(&state.store, state.vault.as_ref(), &request, store::now()).await {
        Ok(_) => Ok(()),
        Err(err @ (DeployError::NoVault | DeployError::NotFound)) => {
            tracing::warn!(
                service = id,
                error = report(&err),
                "deploy on turning auto-deploy back on"
            );
            Ok(())
        }
        Err(err) => Err(ApiError::internal(err)),
    }
}
