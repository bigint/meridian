//! An empty post is the builder's heartbeat.

use std::time::Duration;
use uuid::Uuid;

use axum::body::{Body, Bytes};
use axum::extract::{Path, State};
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use futures_util::StreamExt as _;
use meridian_proto::build::MAX_LOG_POST;
use sqlx::PgConnection;

use super::{Builder, claimed, refuse, without_nul};
use crate::api::{ApiError, AppState};
use crate::deployments::{Status, build_log};
use crate::store::{self, Scope};

/// A builder posts every second, but a quiet build only fails after minutes.
const HEAR_EVERY: Duration = Duration::from_secs(30);

pub(super) enum Unread {
    TooLarge,
    Broken,
}

pub(super) async fn read_capped(body: Body, max: usize) -> Result<Bytes, Unread> {
    let mut stream = body.into_data_stream();
    let mut out = Vec::new();
    while let Some(chunk) = stream.next().await {
        let chunk = chunk.map_err(|_| Unread::Broken)?;
        if out.len() + chunk.len() > max {
            return Err(Unread::TooLarge);
        }
        out.extend_from_slice(&chunk);
    }
    Ok(out.into())
}

/// 409 tells the builder to stop. Each build locks only itself, so builds post side by side.
pub(super) async fn log(
    State(state): State<AppState>,
    builder: Builder,
    Path(id): Path<String>,
    body: Body,
) -> Result<Response, ApiError> {
    let d = match claimed(&state, &builder, &id).await {
        Ok(d) => d,
        Err(refused) => return Ok(refused),
    };
    let chunk = match read_capped(body, MAX_LOG_POST).await {
        Ok(chunk) => chunk,
        Err(Unread::TooLarge) => {
            return Ok(refuse(
                StatusCode::PAYLOAD_TOO_LARGE,
                "Send at most 64 KiB of log at a time.",
            ));
        }
        Err(Unread::Broken) => {
            return Ok(refuse(StatusCode::BAD_REQUEST, "The log couldn't be read."));
        }
    };
    if d.status != Status::Building {
        return Ok(stopped(d.status));
    }
    let text = without_nul(String::from_utf8_lossy(&chunk));
    let now = store::now();
    if text.is_empty() {
        let due = d.heard_at.is_none_or(|heard| now - heard >= HEAR_EVERY);
        if due {
            let mut tx = state.store.write_in(Scope::Build(d.id)).await?;
            let heard = sqlx::query(
                "UPDATE deployments SET heard_at = $1 WHERE id = $2 AND status = 'building'",
            )
            .bind(now)
            .bind(d.id)
            .execute(&mut *tx)
            .await?
            .rows_affected();
            if heard == 0 {
                return Ok(stopped(status(&mut tx, d.id).await?));
            }
            tx.commit().await?;
        }
        return Ok(StatusCode::OK.into_response());
    }

    let mut tx = state.store.write_in(Scope::Build(d.id)).await?;
    if !build_log::post(&mut tx, d.id, &text, now).await? {
        return Ok(stopped(status(&mut tx, d.id).await?));
    }
    tx.commit().await?;
    state.live.build_log(d.id, &text);
    Ok(StatusCode::OK.into_response())
}

async fn status(conn: &mut PgConnection, id: Uuid) -> Result<Status, sqlx::Error> {
    sqlx::query_scalar::<_, Status>("SELECT status FROM deployments WHERE id = $1")
        .bind(id)
        .fetch_one(conn)
        .await
}

fn stopped(status: Status) -> Response {
    refuse(StatusCode::CONFLICT, &format!("This build is {status}."))
}
