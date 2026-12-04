//! GitHub for the new-service form: the connection, and the repositories and
//! branches the token can read.
//!
//! - `GET /api/github` (getGitHub)
//! - `GET /api/github/repos` (listGitHubRepos)
//! - `GET /api/github/repos/{owner}/{repo}/branches` (listGitHubBranches)

use axum::Json;
use axum::extract::State;
use axum::http::StatusCode;
use utoipa_axum::router::OpenApiRouter;
use utoipa_axum::routes;

use super::model::{
    ErrorBody, GitHubBranchList, GitHubMode, GitHubRepo, GitHubRepoList, GitHubStatus,
    ListGitHubBranchesParams, ValueSource,
};
use super::{ApiError, AppState, Path};
use crate::githost::GitError;
use crate::github;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(get_github))
        .routes(routes!(list_github_repos))
        .routes(routes!(list_github_branches))
}

/// Whether Meridian has a GitHub token, and where it comes from
#[utoipa::path(
    get,
    path = "/api/github",
    operation_id = "getGitHub",
    responses(
        (status = 200, description = "The GitHub connection.", body = GitHubStatus),
        (status = 401, description = "Not signed in."),
    )
)]
async fn get_github(State(state): State<AppState>) -> Result<Json<GitHubStatus>, ApiError> {
    // One kept in Settings wins over the environment's GITHUB_PAT, as
    // `github::use_github` sets the client up.
    let kept = github::load_token(&state.store, state.vault.as_ref())
        .await
        .map_err(ApiError::internal)?;
    let token_from = if kept.is_some_and(|t| !t.is_empty()) {
        Some(ValueSource::Settings)
    } else if !state.config.github_token.is_empty() {
        Some(ValueSource::Environment)
    } else {
        None
    };
    Ok(Json(GitHubStatus {
        mode: if token_from.is_some() {
            GitHubMode::Token
        } else {
            GitHubMode::None
        },
        token_from,
        connected: token_from.is_some(),
    }))
}

/// A GitHub failure for the browser: its message is written for people and
/// holds no secret.
fn refused(err: GitError) -> ApiError {
    ApiError::message(StatusCode::BAD_GATEWAY, err.message)
}

/// The repositories the token can read
#[utoipa::path(
    get,
    path = "/api/github/repos",
    operation_id = "listGitHubRepos",
    responses(
        (status = 200, description = "The repositories, by name.", body = GitHubRepoList),
        (status = 401, description = "Not signed in."),
        (status = 502, description = "GitHub isn't connected or didn't answer.", body = ErrorBody),
    )
)]
async fn list_github_repos(
    State(state): State<AppState>,
) -> Result<Json<GitHubRepoList>, ApiError> {
    let repos = state.git.repos().await.map_err(|err| {
        tracing::warn!(error = %err, "list GitHub repositories");
        refused(err)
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
        (status = 401, description = "Not signed in."),
        (status = 502, description = "GitHub isn't connected or didn't answer.", body = ErrorBody),
    )
)]
async fn list_github_branches(
    State(state): State<AppState>,
    Path(ListGitHubBranchesParams { owner, repo }): Path<ListGitHubBranchesParams>,
) -> Result<Json<GitHubBranchList>, ApiError> {
    let repo = format!("{owner}/{repo}");
    let branches = state.git.branches(&repo).await.map_err(|err| {
        tracing::warn!(repo, error = %err, "list GitHub branches");
        refused(err)
    })?;
    Ok(Json(GitHubBranchList { branches }))
}
