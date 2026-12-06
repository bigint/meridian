//! `POST /agent/builds/{id}/finish`: how a build ended. Its image deploys,
//! or it failed, or a newer deployment already went out and it is cancelled.

use std::borrow::Cow;

use axum::body::Body;
use axum::extract::{Path, State};
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use meridian_proto::build::MAX_BUILD_LOG_BYTES;
use meridian_proto::build::{BuildResult, MAX_ERROR_BYTES, MAX_FINISH_BYTES};
use meridian_proto::runtime::report;

use super::log::{read_capped, tail};
use super::{Builder, claimed, image_ref, refuse, without_nul};
use crate::api::{ApiError, AppState};
use crate::deployments::{self, Status, truncate};
use crate::{placement, service, store};

/// Ends the log of a build a newer deployment replaced.
pub const REPLACED_LINE: &str = "A newer deployment replaced this one.\n";

/// What finishing did.
enum Outcome {
    /// This same result was already recorded: a retry whose first answer
    /// the builder never got.
    Repeated,
    /// The build had stopped some other way first, with this status.
    Was(Status),
    Failed,
    /// A newer deployment went out while it built.
    Replaced,
    /// Its image is on its way to the node.
    Deploying,
}

/// Only a building deployment finishes. A retried finish changes nothing:
/// it answers 200 again when its result is the one recorded, so a builder
/// whose first answer was lost learns it landed, and 409 when the build
/// stopped some other way first, cancelled or failed as quiet.
pub(super) async fn finish(
    State(state): State<AppState>,
    builder: Builder,
    Path(id): Path<String>,
    body: Body,
) -> Result<Response, ApiError> {
    let d = match claimed(&state, &builder, &id).await {
        Ok(d) => d,
        Err(refused) => return Ok(refused),
    };
    let unreadable = || refuse(StatusCode::BAD_REQUEST, "The result couldn't be read.");
    let Ok(body) = read_capped(body, MAX_FINISH_BYTES).await else {
        return Ok(unreadable());
    };
    let Some(Ok(result)) = serde_json::Deserializer::from_slice(&body)
        .into_iter::<BuildResult>()
        .next()
    else {
        return Ok(unreadable());
    };

    let now = store::now();
    let mut tx = state.store.write().await?;
    let current = deployments::get(&mut *tx, d.id)
        .await?
        .ok_or(sqlx::Error::RowNotFound)?;
    let svc = service::get(&mut *tx, current.service_id)
        .await?
        .ok_or(sqlx::Error::RowNotFound)?;
    // The image it pushed, or why it failed, as the deployment keeps them.
    let landed = match &result {
        BuildResult::Pushed { digest } if digest.trim().starts_with("sha256:") => Ok(format!(
            "{}@{}",
            image_ref(&builder.tailnet_name, svc.project_id, svc.id, current.id),
            digest.trim()
        )),
        BuildResult::Pushed { .. } => Err("The build finished without an image digest."),
        BuildResult::Failed { error } => Err(error.as_str()),
    }
    .map_err(|error| without_nul(Cow::Borrowed(truncate(error, MAX_ERROR_BYTES))));
    let outcome = if current.status == Status::Building {
        match &landed {
            Ok(image) => land(&mut tx, &current, image, now).await?,
            Err(error) => {
                deployments::set_status(&mut *tx, d.id, Status::Failed, Some(error), now).await?;
                Outcome::Failed
            }
        }
    } else {
        // Only a finish gives a build its image, and no other way of
        // failing one gives it a builder's error: either one recorded is
        // this result's, recorded by an earlier try.
        let repeated = match &landed {
            Ok(image) => current.image.as_ref() == Some(image),
            Err(error) => {
                current.status == Status::Failed && current.error.as_deref() == Some(&**error)
            }
        };
        if repeated {
            Outcome::Repeated
        } else {
            Outcome::Was(current.status)
        }
    };
    tx.commit().await?;

    match outcome {
        Outcome::Repeated => {}
        Outcome::Was(status) => {
            return Ok(refuse(
                StatusCode::CONFLICT,
                &format!("This build was {status}."),
            ));
        }
        Outcome::Failed => state.live.changed(),
        Outcome::Replaced => {
            state.live.build_log(d.id, REPLACED_LINE);
            state.build_logs.append(d.id, REPLACED_LINE.as_bytes());
            state.live.changed();
        }
        Outcome::Deploying => {
            if let Err(err) = placement::place(&state.store, d.service_id).await {
                tracing::warn!(
                    service = %d.service_id,
                    error = report(&err),
                    "place a service"
                );
            }
            state.changed();
        }
    }
    Ok(StatusCode::OK.into_response())
}

/// Lands a built image: it deploys, unless a newer deployment went out
/// while it built.
async fn land(
    tx: &mut store::Tx,
    current: &deployments::Deployment,
    image: &str,
    now: time::OffsetDateTime,
) -> Result<Outcome, sqlx::Error> {
    // A rollback, a redeploy or another build went out while this one
    // built: it is older, so it never deploys over them.
    let newer = sqlx::query_scalar::<_, i64>(
        "SELECT COUNT(*) FROM deployments
         WHERE service_id = $1 AND id > $2 AND status IN ('deploying', 'active')",
    )
    .bind(current.service_id)
    .bind(current.id)
    .fetch_one(&mut **tx)
    .await?;
    if newer > 0 {
        let log =
            sqlx::query_scalar::<_, String>("SELECT build_log FROM deployments WHERE id = $1")
                .bind(current.id)
                .fetch_one(&mut **tx)
                .await?;
        let full = log + REPLACED_LINE;
        let cut = current.build_log_cut || full.len() > MAX_BUILD_LOG_BYTES;
        let kept = tail(&full, MAX_BUILD_LOG_BYTES);
        // Its image is noted, but it never ran, so it is no deployment to
        // roll back to, and its image isn't kept for one.
        sqlx::query(
            "UPDATE deployments SET status = 'cancelled', image = $1, build_log = $2,
               build_log_cut = $3, finished_at = $4
             WHERE id = $5 AND status = 'building'",
        )
        .bind(image)
        .bind(kept)
        .bind(cut)
        .bind(now)
        .bind(current.id)
        .execute(&mut **tx)
        .await?;
        Ok(Outcome::Replaced)
    } else {
        sqlx::query(
            // It runs on the nodes an apply gave it, else on its service's
            // as they are set now.
            "UPDATE deployments SET status = 'deploying', image = $1,
               nodes = COALESCE(nodes, (SELECT array_agg(server_id ORDER BY server_id)
                 FROM service_nodes WHERE service_id = deployments.service_id))
             WHERE id = $2 AND status = 'building'",
        )
        .bind(image)
        .bind(current.id)
        .execute(&mut **tx)
        .await?;
        // A newer image replaces older ones not yet running: they never go
        // live.
        deployments::cancel_older_deploying(&mut **tx, current.service_id, current.id, now).await?;
        Ok(Outcome::Deploying)
    }
}
