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
    ErrorBody, GitHubBranchList, GitHubRepo, GitHubRepoList, GitHubStatus, ListGitHubBranchesParams,
};
use super::{ApiError, AppState, Path};
use crate::githost::{GitError, GitErrorKind};
use crate::github;

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(get_github))
        .routes(routes!(list_github_repos))
        .routes(routes!(list_github_branches))
}

/// Whether Meridian has a GitHub token
#[utoipa::path(
    get,
    path = "/api/github",
    operation_id = "getGitHub",
    responses(
        (status = 200, description = "The GitHub connection.", body = GitHubStatus),
    )
)]
async fn get_github(State(state): State<AppState>) -> Json<GitHubStatus> {
    let connected = github::token_from(&state.store, state.vault.as_ref(), &state.config)
        .await
        .is_some();
    Json(GitHubStatus { connected })
}

/// A GitHub failure for the browser, with its message, which is written for
/// people and holds no secret: 409 when the repository or branch isn't
/// there or the token can't read it, which a person can fix; else 503, as
/// GitHub isn't connected, didn't answer or is rate limited.
pub(super) fn github_failure(err: GitError) -> ApiError {
    match err.kind {
        GitErrorKind::NotFound => ApiError::message(StatusCode::CONFLICT, err.message),
        GitErrorKind::Other | GitErrorKind::RateLimited => ApiError::unavailable(err.message),
    }
}

/// The repositories the token can read
#[utoipa::path(
    get,
    path = "/api/github/repos",
    operation_id = "listGitHubRepos",
    responses(
        (status = 200, description = "The repositories, by name.", body = GitHubRepoList),
        (status = 409, description = "The token can't read the repository.", body = ErrorBody),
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
        (status = 409, description = "The token can't read the repository.", body = ErrorBody),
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
