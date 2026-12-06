//! Deploying: applying staged changes, redeploying, building the newest
//! commit or pulling an image's tag, retrying a build, rolling back, cancelling, and pausing or
//! resuming deploys on push.

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use meridian_proto::runtime::report;
use uuid::Uuid;

use super::convert::{deployment_out, deployment_with_actor};
use super::{Target, deploy_error, deployed, head, pin};
use crate::api::github::github_failure;
use crate::api::model::{AutoDeployInput, Deployment, ErrorBody, IdParams};
use crate::api::{ApiError, AppState, ClientIp, JsonBody, Path, SignedIn};
use crate::auth::{DEPLOY_RETRY_AFTER, User};
use crate::deployments::{self, DeployError, Head, Kind, Pulled};
use crate::githost::GitError;
use crate::service::{self, SourceKind};
use crate::store;

const MSG_TOO_MANY: &str = "Too many deploys; try again in a minute.";

/// 429 when this client has deployed too often in the last minute.
fn check_limit(state: &AppState, ip: &ClientIp) -> Result<(), ApiError> {
    if state.auth.deploys().allow(&ip.0) {
        Ok(())
    } else {
        Err(ApiError::too_many(MSG_TOO_MANY, DEPLOY_RETRY_AFTER))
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
        (status = 404, description = "No such service.", body = ErrorBody),
        (status = 409, description = "Not now; the error says why.", body = ErrorBody),
        (status = 429, description = "Too many deploys; try again in a minute.", body = ErrorBody),
        (status = 503, description = "GitHub, or the image's registry, isn't connected or didn't answer.", body = ErrorBody),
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
        .map_err(|err| deploy_error(err, "service"))?;
    drop(conn);
    let head = if build {
        match head(&state, &source).await {
            Ok(head) => Some(head),
            Err(err) => {
                tracing::warn!(service = %id, error = %err, "read a branch head");
                return Err(github_failure(err));
            }
        }
    } else {
        None
    };
    // An image service runs the staged image's tag as it is now.
    let image = pin(&state, id, &source).await?;
    let d = deployments::apply(
        &state.store,
        state.vault.as_ref(),
        id,
        user.id,
        head.as_ref().map(|head| (&source, head)),
        image.as_deref(),
        store::now(),
    )
    .await
    .map_err(|err| deploy_error(err, "service"))?;
    deployed(&state, &d).await;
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
        (status = 404, description = "No such service.", body = ErrorBody),
        (status = 409, description = "Not now; the error says why.", body = ErrorBody),
        (status = 429, description = "Too many deploys; try again in a minute.", body = ErrorBody),
        (status = 503, description = "The image's registry didn't answer.", body = ErrorBody),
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
        tracing::warn!(service = %id, error = report(&err), "read a branch head");
    }
    let svc = service::get(state.store.read(), id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    // An image service runs its tag as it is now.
    let image = pin(&state, id, &svc.settings.source).await?;
    let d = deployments::redeploy(
        &state.store,
        state.vault.as_ref(),
        id,
        user.id,
        image.as_deref(),
        store::now(),
    )
    .await
    .map_err(|err| deploy_error(err, "service"))?;
    deployed(&state, &d).await;
    Ok(made(&d, &user))
}

/// Build the branch's newest commit, or pull the image's tag, whether auto-deploy is on or not
///
/// A repository service builds its branch's newest commit. An image service
/// pins its tag to the digest it names now and deploys that, unless it
/// already runs it or is deploying it: then the answer is 200 with that
/// deployment, and nothing starts.
#[utoipa::path(
    post,
    path = "/api/services/{id}/deploy-latest",
    operation_id = "deployLatest",
    params(IdParams),
    responses(
        (status = 200, description = "The image is the one already running or deploying: that deployment.", body = Deployment),
        (status = 201, description = "Building the newest commit, or deploying the new image.", body = Deployment),
        (status = 404, description = "No such service.", body = ErrorBody),
        (status = 409, description = "Not now; the error says why.", body = ErrorBody),
        (status = 429, description = "Too many deploys; try again in a minute.", body = ErrorBody),
        (status = 503, description = "GitHub, or the image's registry, isn't connected or didn't answer.", body = ErrorBody),
    )
)]
pub(super) async fn deploy_latest_service(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    ip: ClientIp,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Response, ApiError> {
    check_limit(&state, &ip)?;
    let svc = service::get(state.store.read(), id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    let source = svc.settings.0.source;
    if let Some(pinned) = pin(&state, id, &source).await? {
        let pulled = deployments::pull_latest(
            &state.store,
            state.vault.as_ref(),
            id,
            user.id,
            &pinned,
            store::now(),
        )
        .await
        .map_err(|err| deploy_error(err, "service"))?;
        return match pulled {
            Pulled::New(d) => {
                deployed(&state, &d).await;
                Ok(made(&d, &user))
            }
            Pulled::Running(d) => {
                let out = deployment_with_actor(state.store.read(), &d).await?;
                Ok(Json(out).into_response())
            }
        };
    }
    let head = match head(&state, &source).await {
        Ok(head) => head,
        Err(err) => {
            tracing::warn!(service = %id, error = %err, "read a branch head");
            return Err(github_failure(err));
        }
    };
    let d = deployments::deploy_latest(
        &state.store,
        state.vault.as_ref(),
        id,
        user.id,
        (&source, &head),
        store::now(),
    )
    .await
    .map_err(|err| deploy_error(err, "service"))?;
    deployed(&state, &d).await;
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
/// It is kept only while the service still builds that branch.
async fn know_head(state: &AppState, id: Uuid) -> Result<(), KnowHeadError> {
    let Some(svc) = service::get(state.store.read(), id).await? else {
        return Ok(());
    };
    let source = &svc.settings.source;
    if svc.last_head.is_some() || source.kind != SourceKind::Repo {
        return Ok(());
    }
    let head = head(state, source).await?;
    let mut tx = state.store.write().await?;
    let unchanged = service::get(&mut *tx, id)
        .await?
        .is_some_and(|now| now.last_head.is_none() && now.settings.source.same_branch(source));
    if unchanged {
        service::set_head(&mut *tx, id, &head.sha, store::now()).await?;
        tx.commit().await?;
    }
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
        (status = 404, description = "No such deployment.", body = ErrorBody),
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
    .map_err(|err| deploy_error(err, "deployment"))?;
    deployed(&state, &d).await;
    Ok(made(&d, &user))
}

/// Build a failed or cancelled deployment's commit again, with the service's settings and variables as they are
#[utoipa::path(
    post,
    path = "/api/deployments/{id}/retry",
    operation_id = "retryDeployment",
    params(IdParams),
    responses(
        (status = 201, description = "Queued.", body = Deployment),
        (status = 404, description = "No such deployment.", body = ErrorBody),
        (status = 409, description = "Not now; the error says why.", body = ErrorBody),
        (status = 429, description = "Too many deploys; try again in a minute.", body = ErrorBody),
    )
)]
pub(super) async fn retry_deployment(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    ip: ClientIp,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Response, ApiError> {
    check_limit(&state, &ip)?;
    let d = deployments::retry(
        &state.store,
        state.vault.as_ref(),
        id,
        user.id,
        store::now(),
    )
    .await
    .map_err(|err| deploy_error(err, "deployment"))?;
    deployed(&state, &d).await;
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
        (status = 404, description = "No such deployment.", body = ErrorBody),
        (status = 409, description = "Not now; the error says why.", body = ErrorBody),
    )
)]
pub(super) async fn cancel_deployment(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Json<Deployment>, ApiError> {
    let mut tx = state.store.write().await?;
    let d = deployments::cancel(&mut tx, id, store::now())
        .await
        .map_err(|err| deploy_error(err, "deployment"))?;
    tx.commit().await?;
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
        (status = 404, description = "No such service.", body = ErrorBody),
    )
)]
pub(super) async fn set_service_auto_deploy(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
    JsonBody(input): JsonBody<AutoDeployInput>,
) -> Result<StatusCode, ApiError> {
    let not_found = || ApiError::not_found("service");
    let svc = service::get(state.store.read(), id)
        .await?
        .ok_or_else(not_found)?;
    let settings = &svc.settings;
    // Resuming a paused service also deploys its branch's head, or its
    // image's tag as it is now, if that isn't what runs, so the pushes made
    // while paused deploy.
    let resumes = !input.paused && svc.auto_deploy_paused_at.is_some() && settings.auto_deploy;
    let source = &settings.source;
    let catch_up_to = if !resumes {
        None
    } else if source.kind == SourceKind::Repo {
        match head(&state, source).await {
            Ok(head) => Some(Target::Commit(head)),
            Err(err) => {
                tracing::warn!(service = %svc.id, error = %err, "read a branch head");
                svc.last_head
                    .clone()
                    .map(|sha| Target::Commit(Head { sha, message: None }))
            }
        }
    } else {
        match pin(&state, svc.id, source).await {
            Ok(image) => image.map(Target::Image),
            Err(err) => {
                tracing::warn!(service = %svc.id, error = ?err, "pin an image");
                None
            }
        }
    };
    let now = store::now();
    let mut tx = state.store.write().await?;
    service::get(&mut *tx, id).await?.ok_or_else(not_found)?;
    if input.paused {
        service::pause_auto_deploy(&mut *tx, id, now).await?;
    } else {
        sqlx::query(
            "UPDATE services SET auto_deploy_paused_at = NULL, updated_at = $1 WHERE id = $2",
        )
        .bind(now)
        .bind(id)
        .execute(&mut *tx)
        .await?;
    }
    tx.commit().await?;
    if let Some(to) = catch_up_to {
        catch_up(&state, id, &to, user.id).await?;
    }
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Queues a build of a branch head, or a deployment of an image service's
/// pinned image, unless it is what the service runs. A service that can't
/// deploy, such as one whose variables need `MERIDIAN_SECRETS_KEY`, or
/// whose image changed meanwhile, stays as it is.
async fn catch_up(state: &AppState, id: Uuid, to: &Target, actor: Uuid) -> Result<(), ApiError> {
    let active = deployments::active(state.store.read(), id).await?;
    if active.as_ref().is_some_and(|d| to.runs(d)) {
        return Ok(());
    }
    let request = to.request(id, Kind::Manual, actor);
    match deployments::queue(&state.store, state.vault.as_ref(), &request, store::now()).await {
        Ok(_) => Ok(()),
        Err(err @ (DeployError::NoVault | DeployError::NotFound | DeployError::SourceChanged)) => {
            tracing::warn!(
                service = %id,
                error = report(&err),
                "deploy on turning auto-deploy back on"
            );
            Ok(())
        }
        Err(err) => Err(ApiError::internal(err)),
    }
}
