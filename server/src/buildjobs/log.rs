//! An empty post is the builder's heartbeat.

use std::time::Duration;
use uuid::Uuid;

use axum::body::{Body, Bytes};
use axum::extract::{Path, State};
use axum::http::StatusCode;
use axum::response::{IntoResponse, Response};
use futures_util::StreamExt as _;
use meridian_proto::build::{MAX_BUILD_LOG_BYTES, MAX_LOG_POST};
use sqlx::PgConnection;

use super::{Builder, claimed, refuse, without_nul};
use crate::api::{ApiError, AppState};
use crate::deployments::Status;
use crate::store;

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

/// 409 tells the builder to stop. Builders post every second, so the write lock is held for one statement.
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
            let mut tx = state.store.write().await?;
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

    let mut tx = state.store.write().await?;
    // The whole log comes back only when it is past what is kept.
    let appended = sqlx::query_scalar::<_, Option<String>>(
        "UPDATE deployments SET build_log = build_log || $1, heard_at = $2
         WHERE id = $3 AND status = 'building'
         RETURNING CASE WHEN octet_length(build_log) > $4 THEN build_log END",
    )
    .bind(text.as_ref())
    .bind(now)
    .bind(d.id)
    .bind(i64::try_from(MAX_BUILD_LOG_BYTES).unwrap_or(i64::MAX))
    .fetch_optional(&mut *tx)
    .await?;
    let Some(too_long) = appended else {
        return Ok(stopped(status(&mut tx, d.id).await?));
    };
    if let Some(full) = too_long {
        sqlx::query("UPDATE deployments SET build_log = $1, build_log_cut = true WHERE id = $2")
            .bind(tail(&full, MAX_BUILD_LOG_BYTES))
            .bind(d.id)
            .execute(&mut *tx)
            .await?;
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

pub fn tail(text: &str, max: usize) -> &str {
    if text.len() <= max {
        return text;
    }
    let mut start = text.len() - max;
    let rest = &text.as_bytes()[start..];
    if let Some(newline) = rest.iter().position(|&b| b == b'\n')
        && newline < rest.len() - 1
    {
        return &text[start + newline + 1..];
    }
    while !text.is_char_boundary(start) {
        start += 1;
    }
    &text[start..]
}
