use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use meridian_proto::runtime::report;
use uuid::Uuid;

use super::{Target, deploy_error, deployed, head, pin};
use crate::api::github::github_failure;
use crate::api::model::{Created, IdParams};
use crate::api::{ApiError, AppState, Path, SignedIn};
use crate::deployments::{self, DeployError, Kind, Pulled};
use crate::live::Topic;
use crate::service::{self, SourceKind};
use crate::store;

fn made(d: &deployments::Deployment) -> Response {
    (StatusCode::CREATED, Json(Created { id: d.id })).into_response()
}

/// Deploy the staged changes; a build when they need one
pub(super) async fn apply_service(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Response, ApiError> {
    // Read the staged branch's head now: the last one may be another branch's, or older than GitHub's.
    let mut conn = state.store.read().acquire().await?;
    let (source, build) = deployments::build_source(&mut conn, &state.vault, id)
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
        &state.vault,
        id,
        user.id,
        head.as_ref().map(|head| (&source, head)),
        image.as_deref(),
        store::now(),
    )
    .await
    .map_err(|err| deploy_error(err, "service"))?;
    deployed(&state, &d).await;
    Ok(made(&d))
}

/// Deploy the service again as it is set
pub(super) async fn redeploy_service(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Response, ApiError> {
    let svc = service::get(state.store.read(), id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    // An image service runs its tag as it is now.
    let image = pin(&state, id, &svc.settings.source).await?;
    let d = deployments::redeploy(
        &state.store,
        &state.vault,
        id,
        user.id,
        image.as_deref(),
        store::now(),
    )
    .await
    .map_err(|err| deploy_error(err, "service"))?;
    deployed(&state, &d).await;
    Ok(made(&d))
}

/// Build the newest commit or pull the image's tag, even with auto-deploy off
pub(super) async fn deploy_latest_service(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Response, ApiError> {
    let svc = service::get(state.store.read(), id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    let source = svc.settings.0.source;
    if let Some(pinned) = pin(&state, id, &source).await? {
        let pulled = deployments::pull_latest(
            &state.store,
            &state.vault,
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
                Ok(made(&d))
            }
            Pulled::Running(d) => Ok(Json(Created { id: d.id }).into_response()),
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
        &state.vault,
        id,
        user.id,
        (&source, &head),
        store::now(),
    )
    .await
    .map_err(|err| deploy_error(err, "service"))?;
    deployed(&state, &d).await;
    Ok(made(&d))
}

/// Deploy this deployment's image, settings and variables again, and pause auto-deploy
pub(super) async fn rollback_deployment(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Response, ApiError> {
    let d = deployments::rollback(&state.store, &state.vault, id, user.id, store::now())
        .await
        .map_err(|err| deploy_error(err, "deployment"))?;
    deployed(&state, &d).await;
    Ok(made(&d))
}

/// Rebuild a failed or cancelled deployment's commit with current settings and variables
pub(super) async fn retry_deployment(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<Response, ApiError> {
    let d = deployments::retry(&state.store, &state.vault, id, user.id, store::now())
        .await
        .map_err(|err| deploy_error(err, "deployment"))?;
    deployed(&state, &d).await;
    Ok(made(&d))
}

/// Cancel a queued or building deployment
pub(super) async fn cancel_deployment(
    State(state): State<AppState>,
    _: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let mut tx = state.store.write().await?;
    deployments::cancel(&mut tx, id, store::now())
        .await
        .map_err(|err| deploy_error(err, "deployment"))?;
    tx.commit().await?;
    // The feed tells its service's pages: deployments are in it.
    state.changed([Topic::Deployment(id)]);
    Ok(StatusCode::NO_CONTENT)
}

/// Resume deploying on push
pub(super) async fn set_service_auto_deploy(
    State(state): State<AppState>,
    SignedIn { user, .. }: SignedIn,
    Path(IdParams { id }): Path<IdParams>,
) -> Result<StatusCode, ApiError> {
    let svc = service::get(state.store.read(), id)
        .await?
        .ok_or_else(|| ApiError::not_found("service"))?;
    let settings = &svc.settings;
    // Resuming also deploys what isn't running yet, so pushes made while paused deploy.
    let resumes = svc.auto_deploy_paused_at.is_some() && settings.auto_deploy;
    let source = &settings.source;
    let catch_up_to = if !resumes {
        None
    } else if source.kind == SourceKind::Repo {
        match head(&state, source).await {
            Ok(head) => Some(Target::Commit(head)),
            Err(err) => {
                tracing::warn!(service = %id, error = %err, "read a branch head");
                return Err(github_failure(err));
            }
        }
    } else {
        pin(&state, id, source).await?.map(Target::Image)
    };
    let mut tx = state.store.write().await?;
    let updated = sqlx::query(
        "UPDATE services SET auto_deploy_paused_at = NULL, updated_at = $1 WHERE id = $2",
    )
    .bind(store::now())
    .bind(id)
    .execute(&mut *tx)
    .await?;
    if updated.rows_affected() == 0 {
        return Err(ApiError::not_found("service"));
    }
    tx.commit().await?;
    if let Some(to) = catch_up_to {
        catch_up(&state, id, &to, user.id).await?;
    }
    state.changed(state.service_topics(id));
    Ok(StatusCode::NO_CONTENT)
}

/// A service that can't deploy, such as one whose image changed meanwhile, stays as it is.
async fn catch_up(state: &AppState, id: Uuid, to: &Target, actor: Uuid) -> Result<(), ApiError> {
    let active = deployments::active(state.store.read(), id).await?;
    if active.as_ref().is_some_and(|d| to.runs(d)) {
        return Ok(());
    }
    let request = to.request(id, Kind::Manual, actor);
    match deployments::queue(&state.store, &state.vault, &request, store::now()).await {
        Ok(_) => Ok(()),
        Err(err @ (DeployError::NotFound | DeployError::SourceChanged)) => {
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
