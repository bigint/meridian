use axum::Json;
use axum::Router;
use axum::extract::State;
use axum::http::StatusCode;
use axum::routing::{get, put};

use super::model::{
    GitHubApp, GitHubAppInput, GitHubBranchList, GitHubInstallation, GitHubInstallationList,
    GitHubRepo, GitHubRepoList, GitHubStatus, ListGitHubBranchesParams,
};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::form::FieldErrors;
use crate::githost::{AppKey, GitError, GitErrorKind};
use crate::github::{self, app};
use crate::live::Topic;

pub fn routes() -> Router<AppState> {
    Router::new()
        .route("/api/github", get(get_github))
        .route(
            "/api/github/app",
            put(save_github_app).delete(delete_github_app),
        )
        .route("/api/github/installations", get(list_github_installations))
        .route("/api/github/repos", get(list_github_repos))
        .route(
            "/api/github/repos/{owner}/{repo}/branches",
            get(list_github_branches),
        )
}

/// The GitHub App, if Meridian has one
async fn get_github(State(state): State<AppState>) -> Result<Json<GitHubStatus>, ApiError> {
    let app = app::load(state.store.read()).await?;
    Ok(Json(GitHubStatus {
        connected: state.git.app().is_some(),
        app: app.map(|a| GitHubApp {
            install_url: a.install_url(),
            name: a.name,
            html_url: a.html_url,
            owner: a.owner,
        }),
        webhook_url: app::webhook_url(&state.config),
    }))
}

/// Its message is written for people and holds no secret.
pub(super) fn github_failure(err: GitError) -> ApiError {
    match err.kind {
        GitErrorKind::NotFound => ApiError::message(StatusCode::CONFLICT, err.message),
        GitErrorKind::Other => ApiError::unavailable(err.message),
    }
}

/// Keep the GitHub App made on GitHub, and point its webhook at Meridian
async fn save_github_app(
    State(state): State<AppState>,
    _: SignedIn,
    JsonBody(input): JsonBody<GitHubAppInput>,
) -> Result<StatusCode, ApiError> {
    let mut errors = FieldErrors::new();
    let app_id = input.app_id.trim().parse::<i64>().ok().filter(|id| *id > 0);
    if app_id.is_none() {
        errors.add("app_id", "isn't an App ID, the number on the App's page");
    }
    let pem = input.private_key.trim();
    let key = app_id.and_then(|id| {
        AppKey::from_pem(id, pem)
            .inspect_err(|err| errors.add("private_key", err.message.clone()))
            .ok()
    });
    let (Some(app_id), Some(key)) = (app_id, key) else {
        return Err(ApiError::invalid(errors));
    };
    let info = state.git.app_info(&key).await.map_err(|err| {
        ApiError::invalid(FieldErrors::one(
            "private_key",
            format!("GitHub refused this App ID and key: {}", err.message),
        ))
    })?;
    // A secret of Meridian's own, told to GitHub, so nobody has to type one.
    let mut bytes = [0u8; 32];
    rand::fill(&mut bytes);
    let secret = hex::encode(bytes);
    state
        .git
        .set_webhook(&key, &app::webhook_url(&state.config), &secret)
        .await
        .map_err(|err| {
            ApiError::invalid(FieldErrors::one(
                "base",
                format!("GitHub didn't take the App's webhook: {}", err.message),
            ))
        })?;
    let mut tx = state.store.write().await?;
    app::save(&mut tx, &state.vault, app_id, &info, pem, &secret)
        .await
        .map_err(ApiError::internal)?;
    tx.commit().await?;
    github::use_app(&state.store, &state.vault, &state.git).await;
    tracing::info!(app = info.slug, "kept the GitHub App");
    state.changed([Topic::Settings]);
    Ok(StatusCode::NO_CONTENT)
}

/// Forget the GitHub App; it stays on GitHub until deleted there
async fn delete_github_app(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<StatusCode, ApiError> {
    let mut tx = state.store.write().await?;
    app::forget(&mut tx).await.map_err(ApiError::internal)?;
    tx.commit().await?;
    github::use_app(&state.store, &state.vault, &state.git).await;
    state.changed([Topic::Settings]);
    Ok(StatusCode::NO_CONTENT)
}

/// The accounts the GitHub App is installed on
async fn list_github_installations(
    State(state): State<AppState>,
) -> Result<Json<GitHubInstallationList>, ApiError> {
    let installations = state.git.installations().await.map_err(|err| {
        tracing::warn!(error = %err, "list the GitHub App's installations");
        github_failure(err)
    })?;
    Ok(Json(GitHubInstallationList {
        installations: installations
            .into_iter()
            .map(|i| GitHubInstallation {
                all_repositories: i.repository_selection == "all",
                account: i.account,
                html_url: i.html_url,
            })
            .collect(),
    }))
}

/// The repositories the GitHub App can read
async fn list_github_repos(
    State(state): State<AppState>,
) -> Result<Json<GitHubRepoList>, ApiError> {
    let repos = state.git.repos().await.map_err(|err| {
        tracing::warn!(error = %err, "list GitHub repositories");
        github_failure(err)
    })?;
    let repos = repos
        .into_iter()
        .map(|r| GitHubRepo {
            full_name: r.full_name,
            default_branch: r.default_branch,
            private: r.private,
        })
        .collect();
    Ok(Json(GitHubRepoList { repos }))
}

/// A repository's branches, at most 1,000
async fn list_github_branches(
    State(state): State<AppState>,
    Path(ListGitHubBranchesParams { owner, repo }): Path<ListGitHubBranchesParams>,
) -> Result<Json<GitHubBranchList>, ApiError> {
    let repo = format!("{owner}/{repo}");
    let branches = state.git.branches(&repo).await.map_err(|err| {
        tracing::warn!(repo, error = %err, "list GitHub branches");
        github_failure(err)
    })?;
    Ok(Json(GitHubBranchList { branches }))
}
