//! Deployments: one, a service's list, the fleet's newest, and a build log.

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::{IntoParams, ToSchema};
use uuid::Uuid;

use super::common::NamedRef;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum DeploymentKind {
    Push,
    Manual,
    Rollback,
    Redeploy,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum DeploymentStatus {
    Queued,
    Building,
    Deploying,
    Active,
    Failed,
    Cancelled,
    Removed,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Deployment {
    pub id: Uuid,
    pub service_id: Uuid,
    #[schema(inline)]
    pub kind: DeploymentKind,
    /// The commit it builds; null for a deployment of an image.
    #[schema(required)]
    pub commit_sha: Option<String>,
    /// That commit's message's first line.
    #[schema(required)]
    pub commit_message: Option<String>,
    /// The repository it builds from, `owner/name`; null for a deployment
    /// of an image.
    #[schema(required)]
    pub repo: Option<String>,
    /// The branch it builds from; null for a deployment of an image.
    #[schema(required)]
    pub branch: Option<String>,
    /// What it runs; null until a build pushes one.
    #[schema(required)]
    pub image: Option<String>,
    /// Whether its image can run again: it has one, and its builder's
    /// registry hasn't given it up.
    pub image_available: bool,
    pub status: DeploymentStatus,
    #[schema(required)]
    pub error: Option<String>,
    /// Who asked for it; null for Meridian itself
    #[schema(required)]
    pub actor: Option<String>,
    #[serde(with = "time::serde::rfc3339")]
    pub created_at: OffsetDateTime,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub started_at: Option<OffsetDateTime>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub finished_at: Option<OffsetDateTime>,
}

// The service's last 50, newest first.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct DeploymentList {
    pub deployments: Vec<Deployment>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct BuildLog {
    pub log: String,
    /// True when the log lost its start to the 1 MiB a deployment keeps: log is the end of it.
    pub truncated: bool,
    pub status: DeploymentStatus,
    pub deployment: Deployment,
    /// How many days ClickHouse keeps logs.
    pub log_days: i64,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct RecentDeployment {
    #[serde(flatten)]
    pub deployment: Deployment,
    pub service: NamedRef,
    pub project: NamedRef,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct RecentDeploymentList {
    pub deployments: Vec<RecentDeployment>,
}

// `GET /api/deployments`. The handler checks both, so a wrong status or
// limit is a form error under its name.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct ListRecentDeploymentsParams {
    /// Comma list of statuses
    #[serde(default)]
    pub status: String,
    #[param(value_type = Option<isize>, minimum = 1, maximum = 100)]
    pub limit: Option<i64>,
}
