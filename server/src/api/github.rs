//! GitHub: the App Meridian reads repositories as (made by hand on GitHub,
//! its keys pasted and kept, and forgotten), the accounts it is installed
//! on, and the repositories and branches it can read.
//!
//! - `GET /api/github` (getGitHub)
//! - `PUT /api/github/app` (saveGitHubApp)
//! - `DELETE /api/github/app` (deleteGitHubApp)
//! - `GET /api/github/installations` (listGitHubInstallations)
//! - `GET /api/github/repos` (listGitHubRepos)
//! - `GET /api/github/repos/{owner}/{repo}/branches` (listGitHubBranches)

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{
    ErrorBody, FormErrors, GitHubApp, GitHubAppInput, GitHubBranchList, GitHubInstallation,
    GitHubInstallationList, GitHubRepo, GitHubRepoList, GitHubStatus, ListGitHubBranchesParams,
};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::form::FieldErrors;
use crate::githost::{AppKey, GitError, GitErrorKind};
use crate::github::{self, app};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(get_github))
        .routes(routes!(save_github_app, delete_github_app))
        .routes(routes!(list_github_installations))
        .routes(routes!(list_github_repos))
        .routes(routes!(list_github_branches))
}

/// The GitHub App, if Meridian has one
#[utoipa::path(
    get,
    path = "/api/github",
    operation_id = "getGitHub",
    responses(
        (status = 200, description = "The GitHub App.", body = GitHubStatus),
    )
)]
async fn get_github(State(state): State<AppState>) -> Result<Json<GitHubStatus>, ApiError> {
    let app = app::load(state.store.read()).await?;
    Ok(Json(GitHubStatus {
        connected: state.git.config().app.is_some(),
        can_keep: state.vault.is_some(),
        app: app.map(|a| GitHubApp {
            install_url: a.install_url(),
            name: a.name,
            slug: a.slug,
            html_url: a.html_url,
            owner: a.owner,
        }),
        webhook_url: app::webhook_url(&state.config),
    }))
}

/// A GitHub failure for the browser, with its message, which is written for
/// people and holds no secret: 409 when the repository or branch isn't
/// there or the App can't read it, which a person can fix; else 503, as
/// GitHub isn't connected, didn't answer or is rate limited.
pub(super) fn github_failure(err: GitError) -> ApiError {
    match err.kind {
        GitErrorKind::NotFound => ApiError::message(StatusCode::CONFLICT, err.message),
        GitErrorKind::Other | GitErrorKind::RateLimited => ApiError::unavailable(err.message),
    }
}

/// Keep the GitHub App made on GitHub, and point its webhook at Meridian
#[utoipa::path(
    put,
    path = "/api/github/app",
    operation_id = "saveGitHubApp",
    request_body(content = GitHubAppInput, content_type = "application/json"),
    responses(
        (status = 204, description = "Kept."),
        (status = 422, description = "A field is missing, or GitHub refused the App ID and key or the webhook.", body = FormErrors),
    )
)]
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
    if state.vault.is_none() {
        errors.add("base", "can't be kept without MERIDIAN_SECRETS_KEY");
    }
    let (Some(app_id), Some(key)) = (app_id, key) else {
        return Err(ApiError::invalid(errors));
    };
    if !errors.is_empty() {
        return Err(ApiError::invalid(errors));
    }
    let info = state.git.app_info(&key).await.map_err(|err| {
        ApiError::invalid(FieldErrors::one(
            "private_key",
            format!("GitHub refused this App ID and key: {}", err.message),
        ))
    })?;
    // A secret of Meridian's own, which GitHub is told along with where to
    // send: nobody has to type one.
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
    app::save(&mut tx, state.vault.as_ref(), app_id, &info, pem, &secret)
        .await
        .map_err(ApiError::internal)?;
    tx.commit().await?;
    github::use_app(&state.store, state.vault.as_ref(), &state.git).await;
    tracing::info!(app = info.slug, "kept the GitHub App");
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Forget the GitHub App; it stays on GitHub until deleted there
#[utoipa::path(
    delete,
    path = "/api/github/app",
    operation_id = "deleteGitHubApp",
    responses(
        (status = 204, description = "Forgotten."),
    )
)]
async fn delete_github_app(
    State(state): State<AppState>,
    _: SignedIn,
) -> Result<StatusCode, ApiError> {
    let mut tx = state.store.write().await?;
    app::forget(&mut tx).await.map_err(ApiError::internal)?;
    tx.commit().await?;
    github::use_app(&state.store, state.vault.as_ref(), &state.git).await;
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// The accounts the GitHub App is installed on
#[utoipa::path(
    get,
    path = "/api/github/installations",
    operation_id = "listGitHubInstallations",
    responses(
        (status = 200, description = "The installations, by account.", body = GitHubInstallationList),
        (status = 503, description = "There is no App, or GitHub didn't answer.", body = ErrorBody),
    )
)]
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
#[utoipa::path(
    get,
    path = "/api/github/repos",
    operation_id = "listGitHubRepos",
    responses(
        (status = 200, description = "The repositories, by name.", body = GitHubRepoList),
        (status = 409, description = "The App can't read the repository.", body = ErrorBody),
        (status = 503, description = "GitHub isn't connected or didn't answer.", body = ErrorBody),
    )
)]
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
#[utoipa::path(
    get,
    path = "/api/github/repos/{owner}/{repo}/branches",
    operation_id = "listGitHubBranches",
    params(ListGitHubBranchesParams),
    responses(
        (status = 200, description = "The branches.", body = GitHubBranchList),
        (status = 409, description = "The App can't read the repository.", body = ErrorBody),
        (status = 503, description = "GitHub isn't connected or didn't answer.", body = ErrorBody),
    )
)]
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
