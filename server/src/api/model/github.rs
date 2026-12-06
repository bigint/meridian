//! GitHub: the App Meridian reads repositories as, the accounts it is
//! installed on, and the repositories and branches it can read.

use serde::{Deserialize, Serialize};
use utoipa::{IntoParams, ToSchema};

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct GitHubStatus {
    /// Whether Meridian has a GitHub App whose key it can open.
    pub connected: bool,
    /// False without `MERIDIAN_SECRETS_KEY`, which seals the App's key.
    pub can_keep: bool,
    /// The App; null until one is made.
    #[schema(required)]
    pub app: Option<GitHubApp>,
    /// The App's webhook URL: `MERIDIAN_URL`'s `/hooks/github`.
    pub webhook_url: String,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct GitHubApp {
    pub name: String,
    pub slug: String,
    /// Its page on GitHub.
    pub html_url: String,
    /// The account that owns it.
    pub owner: String,
    /// Where an account installs it, picking repositories.
    pub install_url: String,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct GitHubInstallation {
    /// The user or organization.
    pub account: String,
    /// Its settings page on GitHub, where repositories are picked.
    pub html_url: String,
    /// Whether it reaches every repository of the account, not picked ones.
    pub all_repositories: bool,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct GitHubInstallationList {
    pub installations: Vec<GitHubInstallation>,
}

// No `Debug`: it carries the App's key.
#[derive(Clone, Deserialize, ToSchema)]
pub struct GitHubAppInput {
    /// The App ID on the App's page on GitHub.
    #[serde(default)]
    #[schema(required)]
    pub app_id: String,
    /// The private key GitHub made for the App, as its .pem file holds it.
    #[serde(default)]
    #[schema(required)]
    pub private_key: String,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct GitHubRepo {
    pub full_name: String,
    pub default_branch: String,
    pub private: bool,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct GitHubRepoList {
    pub repos: Vec<GitHubRepo>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct GitHubBranchList {
    pub branches: Vec<String>,
}

// `GET /api/github/repos/{owner}/{repo}/branches`.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Path)]
pub struct ListGitHubBranchesParams {
    pub owner: String,
    pub repo: String,
}
