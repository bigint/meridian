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

pub const REPLACED_LINE: &str = "A newer deployment replaced this one.\n";

enum Outcome {
    /// A retry whose first answer the builder never got.
    Repeated,
    Was(Status),
    Failed,
    Replaced,
    Deploying,
}

/// A retried finish answers 200 when its result is the one recorded, 409 when the build stopped some other way first.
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
    let outcome = settle(&mut tx, &current, &landed, now).await?;
    tx.commit().await?;
    Ok(answer(&state, &d, outcome).await)
}

async fn settle(
    tx: &mut store::Tx,
    current: &deployments::Deployment,
    landed: &Result<String, Cow<'_, str>>,
    now: time::OffsetDateTime,
) -> Result<Outcome, sqlx::Error> {
    let outcome = if current.status == Status::Building {
        match landed {
            Ok(image) => land(tx, current, image, now).await?,
            Err(error) => {
                deployments::set_status(&mut **tx, current.id, Status::Failed, Some(error), now)
                    .await?;
                Outcome::Failed
            }
        }
    } else {
        // Only a finish sets an image or a builder's error, so either one recorded came from an earlier try.
        let repeated = match landed {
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
    Ok(outcome)
}

async fn answer(state: &AppState, d: &deployments::Deployment, outcome: Outcome) -> Response {
    match outcome {
        Outcome::Repeated => {}
        Outcome::Was(status) => {
            return refuse(StatusCode::CONFLICT, &format!("This build was {status}."));
        }
        Outcome::Failed => state.live.changed(),
        Outcome::Replaced => {
            state.live.build_log(d.id, REPLACED_LINE);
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
    StatusCode::OK.into_response()
}

async fn land(
    tx: &mut store::Tx,
    current: &deployments::Deployment,
    image: &str,
    now: time::OffsetDateTime,
) -> Result<Outcome, sqlx::Error> {
    // An older build never deploys over a newer rollback, redeploy or build.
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
        // It never ran, so it is no rollback target and its image isn't kept.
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
            // On the nodes an apply gave it, else on its service's current ones.
            "UPDATE deployments SET status = 'deploying', image = $1,
               nodes = COALESCE(nodes, (SELECT array_agg(server_id ORDER BY server_id)
                 FROM service_nodes WHERE service_id = deployments.service_id))
             WHERE id = $2 AND status = 'building'",
        )
        .bind(image)
        .bind(current.id)
        .execute(&mut **tx)
        .await?;
        deployments::cancel_older_deploying(&mut **tx, current.service_id, current.id, now).await?;
        Ok(Outcome::Deploying)
    }
}
