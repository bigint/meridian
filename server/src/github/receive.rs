//! `POST /hooks/github`: the App's webhook. Outside `/api`, so no session
//! or Origin is asked for, and any host may reach it (the internet reaches
//! it under another name than `MERIDIAN_URL`, maybe): each delivery is
//! signed with the App's webhook secret, and one that isn't is refused.
//!
//! A push is answered in the background, so GitHub hears back at once; an
//! installation added, changed or removed makes the client list them
//! again. Everything else is taken and ignored.

use axum::Router;
use axum::body::{Body, to_bytes};
use axum::extract::State;
use axum::http::{HeaderMap, StatusCode};
use axum::routing::post;
use hmac::{Hmac, KeyInit as _, Mac as _};
use serde::Deserialize;
use sha2::Sha256;

use super::app::{self, WEBHOOK_PATH};
use super::push::{self, Push};
use crate::api::AppState;

type HmacSha256 = Hmac<Sha256>;

/// The largest delivery GitHub sends.
const MAX_DELIVERY: usize = 25 << 20;
/// A branch's head when the push deleted it.
const NO_COMMIT: &str = "0000000000000000000000000000000000000000";

pub fn routes() -> Router<AppState> {
    Router::new().route(WEBHOOK_PATH, post(receive))
}

/// What Meridian reads of a push delivery.
#[derive(Deserialize)]
struct PushEvent {
    #[serde(rename = "ref")]
    git_ref: String,
    #[serde(default)]
    before: String,
    #[serde(default)]
    after: String,
    repository: Repository,
    #[serde(default)]
    head_commit: Option<HeadCommit>,
}

#[derive(Deserialize)]
struct Repository {
    full_name: String,
}

#[derive(Deserialize)]
struct HeadCommit {
    #[serde(default)]
    message: String,
}

async fn receive(State(state): State<AppState>, headers: HeaderMap, body: Body) -> StatusCode {
    let Ok(body) = to_bytes(body, MAX_DELIVERY).await else {
        return StatusCode::PAYLOAD_TOO_LARGE;
    };
    let Some(secret) = app::webhook_secret(&state.store, state.vault.as_ref()).await else {
        return StatusCode::NOT_FOUND;
    };
    if !signed(&secret, &headers, &body) {
        tracing::warn!("a GitHub delivery wasn't signed with the App's webhook secret");
        return StatusCode::UNAUTHORIZED;
    }
    let event = headers
        .get("x-github-event")
        .and_then(|v| v.to_str().ok())
        .unwrap_or_default();
    match event {
        "push" => {
            let Ok(event) = serde_json::from_slice::<PushEvent>(&body) else {
                return StatusCode::BAD_REQUEST;
            };
            let Some(branch) = event.git_ref.strip_prefix("refs/heads/") else {
                return StatusCode::NO_CONTENT;
            };
            if event.after.is_empty() || event.after == NO_COMMIT {
                return StatusCode::NO_CONTENT;
            }
            let push = Push {
                repo: event.repository.full_name,
                branch: branch.to_owned(),
                before: event.before,
                after: event.after,
                message: event.head_commit.map(|c| c.message),
            };
            tracing::info!(
                repo = push.repo,
                branch = push.branch,
                sha = push.after,
                "GitHub sent a push"
            );
            tokio::spawn(async move { push::on_push(&state, &push).await });
            StatusCode::ACCEPTED
        }
        "installation" | "installation_repositories" => {
            state.git.forget_installations();
            state.changed();
            StatusCode::NO_CONTENT
        }
        _ => StatusCode::NO_CONTENT,
    }
}

/// Whether `X-Hub-Signature-256` is the HMAC of `body` under `secret`,
/// compared in constant time.
fn signed(secret: &str, headers: &HeaderMap, body: &[u8]) -> bool {
    let Some(given) = headers
        .get("x-hub-signature-256")
        .and_then(|v| v.to_str().ok())
        .and_then(|v| v.strip_prefix("sha256="))
        .and_then(|v| hex::decode(v).ok())
    else {
        return false;
    };
    let Ok(mut mac) = HmacSha256::new_from_slice(secret.as_bytes()) else {
        return false;
    };
    mac.update(body);
    mac.verify_slice(&given).is_ok()
}
