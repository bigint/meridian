//! GitHub: the connection, and the repositories and branches it can read.

use serde::{Deserialize, Serialize};
use utoipa::{IntoParams, ToSchema};

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct GitHubStatus {
    /// Whether Meridian has a GitHub token.
    pub connected: bool,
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
