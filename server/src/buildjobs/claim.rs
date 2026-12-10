use std::collections::BTreeMap;

use axum::Json;
use axum::body::Body;
use axum::extract::State;
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use meridian_proto::build::{BuildJob, COMMIT_SHA_ARG, ClaimRequest, DEPLOYMENT_ID_ARG};
use uuid::Uuid;

use super::prune::read_json;
use super::{Builder, image_ref, sweep};
use crate::api::{ApiError, AppState};
use crate::deployments::{Deployment, Status};
use crate::live::Topic;
use crate::service::Service;
use crate::store::Store;
use crate::vault::Vault;
use crate::{deployments, service, store};

/// Lets go of the builds this builder holds but no longer runs, so one whose answer it never got goes out again at once.
/// A builder asks every few seconds; with nothing for it to take and nothing to let go, that writes nothing.
pub(super) async fn claim(
    State(state): State<AppState>,
    builder: Builder,
    body: Body,
) -> Result<Response, ApiError> {
    let req: ClaimRequest = match read_json(body).await {
        Ok(req) => req,
        Err(refused) => return Ok(refused),
    };
    let limit = builder.server.build_concurrency;
    if !work_for(&state.store, builder.server.id, limit, &req.running).await? {
        return Ok(StatusCode::NO_CONTENT.into_response());
    }
    let now = store::now();
    let mut tx = state.store.write().await?;
    let let_go = sweep::let_go(&mut tx, builder.server.id, &req.running, now).await?;
    let full = held(&mut tx, builder.server.id).await? >= i64::from(limit);
    let next = if full {
        None
    } else {
        deployments::oldest_queued(&mut *tx, &req.running).await?
    };
    let Some(d) = next else {
        tx.commit().await?;
        if let_go {
            // The feed tells the pages: deployments are in it.
            state.live.publish([Topic::Projects]);
        }
        return Ok(StatusCode::NO_CONTENT.into_response());
    };
    let svc = service::get(&mut *tx, d.service_id)
        .await?
        .ok_or(sqlx::Error::RowNotFound)?;
    let built = match (d.settings.source.branch(), d.commit_sha.as_deref()) {
        (Some((repo, branch)), Some(commit)) => {
            build_args(&state.vault, &d, &svc, (repo, branch, commit))
                .map(|args| (repo.to_owned(), commit.to_owned(), args))
        }
        _ => Err("it names no repository, branch and commit to build".to_owned()),
    };
    let (repo, commit, build_args) = match built {
        Ok(built) => built,
        Err(why) => {
            // Claiming it again won't change that, so it fails and the next claim takes the next one.
            tracing::warn!(deployment = %d.id, error = %why, "build variables");
            deployments::set_status(&mut *tx, d.id, Status::Failed, Some(&why), now).await?;
            tx.commit().await?;
            state
                .live
                .publish(state.deployment_topics(d.id, d.service_id));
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
        image: image_ref(builder.address, svc.project_id, svc.id, d.id),
        build_args,
    };
    state
        .live
        .publish(state.deployment_topics(d.id, d.service_id));
    Ok(Json(job).into_response())
}

/// A build is queued and the builder has room for it, or it holds one it no longer runs.
async fn work_for(
    store: &Store,
    builder: Uuid,
    limit: i32,
    running: &[Uuid],
) -> Result<bool, sqlx::Error> {
    sqlx::query_scalar::<_, bool>(
        "SELECT (EXISTS (SELECT 1 FROM deployments WHERE status = 'queued' AND NOT (id = ANY($3)))
                 AND (SELECT count(*) FROM deployments
                      WHERE status = 'building' AND builder_id = $1) < $2)
             OR EXISTS (SELECT 1 FROM deployments
                        WHERE status = 'building' AND builder_id = $1 AND NOT (id = ANY($3)))",
    )
    .bind(builder)
    .bind(i64::from(limit))
    .bind(running)
    .fetch_one(store.read())
    .await
}

async fn held(conn: &mut sqlx::PgConnection, builder: Uuid) -> Result<i64, sqlx::Error> {
    sqlx::query_scalar::<_, i64>(
        "SELECT count(*) FROM deployments WHERE status = 'building' AND builder_id = $1",
    )
    .bind(builder)
    .fetch_one(conn)
    .await
}

/// Meridian's names win over any the user set, as in the container's environment.
fn build_args(
    vault: &Vault,
    d: &Deployment,
    svc: &Service,
    (repo, branch, commit): (&str, &str, &str),
) -> Result<BTreeMap<String, String>, String> {
    let mut args = match &d.variables {
        Some(sealed) => service::open_deployment_variables(vault, svc.id, sealed)
            .map_err(|_| "its variables can't be opened with this MERIDIAN_SECRETS_KEY")?,
        None => BTreeMap::new(),
    };
    for (name, value) in [
        (COMMIT_SHA_ARG, commit.to_owned()),
        ("MERIDIAN_GIT_BRANCH", branch.to_owned()),
        ("MERIDIAN_GIT_REPO", repo.to_owned()),
        (DEPLOYMENT_ID_ARG, d.id.to_string()),
        ("MERIDIAN_SERVICE_NAME", svc.name.clone()),
    ] {
        args.insert(name.to_owned(), value);
    }
    Ok(args)
}
