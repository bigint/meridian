//! GitHub: the connection, and the repositories and branches it can read.

use serde::{Deserialize, Serialize};
use utoipa::openapi::RefOr;
use utoipa::openapi::schema::Schema;
use utoipa::{IntoParams, ToSchema};

use super::integrations::ValueSource;
use super::schema::{described_enum, nullable_enum};

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum GitHubMode {
    Token,
    None,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct GitHubStatus {
    #[schema(schema_with = mode)]
    pub mode: GitHubMode,
    #[schema(schema_with = token_from, required)]
    pub token_from: Option<ValueSource>,
    pub connected: bool,
}

fn mode() -> RefOr<Schema> {
    described_enum::<GitHubMode>("How Meridian reaches GitHub now.")
}

fn token_from() -> RefOr<Schema> {
    nullable_enum::<ValueSource>(Some(
        "Where the personal access token comes from, when there is one.",
    ))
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
