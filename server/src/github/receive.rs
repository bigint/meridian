//! Outside `/api`, so any host may reach it: each delivery is checked against the webhook secret.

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
use crate::live::Topic;

type HmacSha256 = Hmac<Sha256>;

// GitHub's largest delivery.
const MAX_DELIVERY: usize = 25 << 20;
// GitHub's head for a deleted branch.
const NO_COMMIT: &str = "0000000000000000000000000000000000000000";

pub fn routes() -> Router<AppState> {
    Router::new().route(WEBHOOK_PATH, post(receive))
}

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
    let Some(secret) = app::webhook_secret(&state.store, &state.vault).await else {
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
            state.changed([Topic::Settings]);
            StatusCode::NO_CONTENT
        }
        _ => StatusCode::NO_CONTENT,
    }
}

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
