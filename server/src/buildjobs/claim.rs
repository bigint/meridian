//! `POST /agent/builds/claim`: the oldest queued deployment, for this
//! builder.

use std::collections::BTreeMap;

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use meridian_proto::build::{BuildJob, COMMIT_SHA_ARG, DEPLOYMENT_ID_ARG};

use super::{Builder, image_ref, sweep};
use crate::api::{ApiError, AppState};
use crate::deployments::{Deployment, Status};
use crate::service::Service;
use crate::vault::Vault;
use crate::{deployments, service, store};

/// Moves the oldest queued deployment to building, for this builder: 200
/// with the job, or 204 when nothing is queued. First it lets go of the
/// builds this builder claimed before and is done with (see
/// [`sweep::let_go`]), so one whose claim it never heard back from goes
/// out again at once.
pub(super) async fn claim(
    State(state): State<AppState>,
    builder: Builder,
) -> Result<Response, ApiError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    let let_go = sweep::let_go(&mut tx, builder.server.id, now).await?;
    let Some(d) = deployments::oldest_queued(&mut *tx).await? else {
        tx.commit().await?;
        if let_go {
            state.live.changed();
        }
        return Ok(StatusCode::NO_CONTENT.into_response());
    };
    let svc = service::get(&mut *tx, d.service_id)
        .await?
        .ok_or(sqlx::Error::RowNotFound)?;
    let built = match (d.settings.source.branch(), d.commit_sha.as_deref()) {
        (Some((repo, branch)), Some(commit)) => {
            build_args(state.vault.as_ref(), &d, &svc, (repo, branch, commit))
                .map(|args| (repo.to_owned(), commit.to_owned(), args))
        }
        _ => Err("it names no repository, branch and commit to build".to_owned()),
    };
    let (repo, commit, build_args) = match built {
        Ok(built) => built,
        Err(why) => {
            // It can't build as made, and claiming it again won't change
            // that: it fails, and the next claim takes the next one.
            tracing::warn!(deployment = %d.id, error = %why, "build variables");
            deployments::set_status(&mut *tx, d.id, Status::Failed, Some(&why), now).await?;
            tx.commit().await?;
            state.live.changed();
            return Ok(StatusCode::NO_CONTENT.into_response());
        }
    };
    sqlx::query(
        "UPDATE deployments SET status = 'building', started_at = $1, builder_id = $2
         WHERE id = $3 AND status = 'queued'",
    )
    .bind(now)
    .bind(builder.server.id)
    .bind(d.id)
    .execute(&mut *tx)
    .await?;
    tx.commit().await?;
    let settings = &d.settings;
    let job = BuildJob {
        id: d.id,
        repo,
        commit,
        root_dir: settings.source.root_dir.clone(),
        dockerfile_path: settings.source.dockerfile_path.clone(),
        build_command: settings.build_command.clone(),
        start_command: settings.start_command.clone(),
        image: image_ref(&builder.tailnet_name, svc.project_id, svc.id, d.id),
        build_args,
    };
    state.live.changed();
    Ok(Json(job).into_response())
}

/// The variables a build sees, Railpack or Dockerfile: those the
/// deployment was made with, and Meridian's names for the build on top of
/// any the user set, as the container's environment has them. Says why when
/// the variables can't be opened.
fn build_args(
    vault: Option<&Vault>,
    d: &Deployment,
    svc: &Service,
    (repo, branch, commit): (&str, &str, &str),
) -> Result<BTreeMap<String, String>, String> {
    let mut args = match &d.variables {
        Some(sealed) => {
            let vault =
                vault.ok_or("its variables are sealed and MERIDIAN_SECRETS_KEY isn't set")?;
            service::open_deployment_variables(vault, svc.id, sealed)
                .map_err(|_| "its variables can't be opened with this MERIDIAN_SECRETS_KEY")?
        }
        None => BTreeMap::new(),
    };
    for (name, value) in [
        (COMMIT_SHA_ARG, commit.to_owned()),
        ("MERIDIAN_GIT_BRANCH", branch.to_owned()),
        ("MERIDIAN_GIT_REPO", repo.to_owned()),
        (DEPLOYMENT_ID_ARG, d.id.to_string()),
        ("MERIDIAN_SERVICE_NAME", svc.name.clone()),
        ("MERIDIAN_PROJECT_NAME", svc.project_name.clone()),
    ] {
        args.insert(name.to_owned(), value);
    }
    Ok(args)
}
