//! GitHub: the App Meridian reads repositories as (made from a manifest on
//! GitHub, kept, pointed elsewhere and forgotten), the accounts it is
//! installed on, and the repositories and branches it can read.
//!
//! - `GET /api/github` (getGitHub)
//! - `POST /api/github/manifest` (createGitHubManifest): the form a browser
//!   posts to GitHub to make the App.
//! - `POST /api/github/app` (createGitHubApp): GitHub's code for the App it
//!   made, turned into the App and kept.
//! - `PUT /api/github/app/webhook` (updateGitHubWebhook)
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
    GitHubInstallationList, GitHubManifest, GitHubManifestInput, GitHubRepo, GitHubRepoList,
    GitHubStatus, GitHubWebhookInput, ListGitHubBranchesParams,
};
use super::{ApiError, AppState, JsonBody, Path, SignedIn};
use crate::form::FieldErrors;
use crate::githost::{GitError, GitErrorKind};
use crate::github::{self, app};

pub fn routes() -> OpenApiRouter<AppState> {
    OpenApiRouter::new()
        .routes(routes!(get_github))
        .routes(routes!(create_github_manifest))
        .routes(routes!(create_github_app, delete_github_app))
        .routes(routes!(update_github_webhook))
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
            webhook_url: a.webhook_url,
        }),
        default_webhook_url: app::default_webhook_url(&state.config),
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

/// Whether `org` can be a GitHub account's name.
fn account_name(org: &str) -> bool {
    (1..=39).contains(&org.len())
        && org.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'-')
        && !org.starts_with('-')
}

/// The form that makes the GitHub App on GitHub
#[utoipa::path(
    post,
    path = "/api/github/manifest",
    operation_id = "createGitHubManifest",
    request_body(content = GitHubManifestInput, content_type = "application/json"),
    responses(
        (status = 200, description = "The form to post to GitHub.", body = GitHubManifest),
        (status = 422, description = "The organization or webhook address isn't one.", body = FormErrors),
    )
)]
async fn create_github_manifest(
    State(state): State<AppState>,
    _: SignedIn,
    JsonBody(input): JsonBody<GitHubManifestInput>,
) -> Result<Json<GitHubManifest>, ApiError> {
    let mut errors = FieldErrors::new();
    let org = input
        .org
        .as_deref()
        .map(str::trim)
        .filter(|o| !o.is_empty());
    if org.is_some_and(|o| !account_name(o)) {
        errors.add("org", "isn't a GitHub organization's name");
    }
    let webhook_url = app::check_webhook_url(&input.webhook_url)
        .inspect_err(|message| errors.add("webhook_url", *message));
    if state.vault.is_none() {
        errors.add("base", "can't be kept without MERIDIAN_SECRETS_KEY");
    }
    let Ok(webhook_url) = webhook_url else {
        return Err(ApiError::invalid(errors));
    };
    if !errors.is_empty() {
        return Err(ApiError::invalid(errors));
    }
    let form = app::manifest(&state.config, org, &webhook_url);
    Ok(Json(GitHubManifest {
        action: form.action,
        manifest: form.manifest,
        state: form.state,
    }))
}

/// Keep the GitHub App GitHub made from Meridian's manifest
#[utoipa::path(
    post,
    path = "/api/github/app",
    operation_id = "createGitHubApp",
    request_body(content = GitHubAppInput, content_type = "application/json"),
    responses(
        (status = 204, description = "Made and kept."),
        (status = 422, description = "The state isn't Meridian's or is too old, or GitHub refused the code.", body = FormErrors),
    )
)]
async fn create_github_app(
    State(state): State<AppState>,
    _: SignedIn,
    JsonBody(input): JsonBody<GitHubAppInput>,
) -> Result<StatusCode, ApiError> {
    let Some(webhook_url) = app::read_state(&state.config.secret_key, &input.state) else {
        return Err(ApiError::invalid(FieldErrors::one(
            "state",
            "isn't one Meridian made in the last hour: make the App again",
        )));
    };
    let made = state
        .git
        .convert_manifest(input.code.trim())
        .await
        .map_err(|err| ApiError::invalid(FieldErrors::one("code", err.message)))?;
    let mut tx = state.store.write().await?;
    app::save(&mut tx, state.vault.as_ref(), &made, &webhook_url)
        .await
        .map_err(ApiError::internal)?;
    tx.commit().await?;
    github::use_app(&state.store, state.vault.as_ref(), &state.git).await;
    tracing::info!(app = made.slug, "made the GitHub App");
    state.changed();
    Ok(StatusCode::NO_CONTENT)
}

/// Point the GitHub App's webhook at another address
#[utoipa::path(
    put,
    path = "/api/github/app/webhook",
    operation_id = "updateGitHubWebhook",
    request_body(content = GitHubWebhookInput, content_type = "application/json"),
    responses(
        (status = 204, description = "GitHub sends there now."),
        (status = 404, description = "There is no App.", body = ErrorBody),
        (status = 422, description = "The address isn't one, or GitHub refused it.", body = FormErrors),
    )
)]
async fn update_github_webhook(
    State(state): State<AppState>,
    _: SignedIn,
    JsonBody(input): JsonBody<GitHubWebhookInput>,
) -> Result<StatusCode, ApiError> {
    if app::load(state.store.read()).await?.is_none() {
        return Err(ApiError::not_found("GitHub App"));
    }
    let url = app::check_webhook_url(&input.webhook_url)
        .map_err(|message| ApiError::invalid(FieldErrors::one("webhook_url", message)))?;
    state
        .git
        .set_webhook_url(&url)
        .await
        .map_err(|err| ApiError::invalid(FieldErrors::one("webhook_url", err.message)))?;
    let mut tx = state.store.write().await?;
    app::set_webhook_url(&mut tx, &url).await?;
    tx.commit().await?;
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
