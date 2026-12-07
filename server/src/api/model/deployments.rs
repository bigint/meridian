use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::{IntoParams, ToSchema};
use uuid::Uuid;

use super::common::NamedRef;
use crate::deployments::{Kind, Status};

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Deployment {
    pub id: Uuid,
    pub service_id: Uuid,
    #[schema(inline)]
    pub kind: Kind,
    /// Null for an image deployment.
    #[schema(required)]
    pub commit_sha: Option<String>,
    /// That commit's message's first line.
    #[schema(required)]
    pub commit_message: Option<String>,
    /// `owner/name`; null for an image deployment.
    #[schema(required)]
    pub repo: Option<String>,
    /// Null for an image deployment.
    #[schema(required)]
    pub branch: Option<String>,
    /// Null until a build pushes one.
    #[schema(required)]
    pub image: Option<String>,
    /// It has one, and its builder's registry hasn't given it up.
    pub image_available: bool,
    pub status: Status,
    #[schema(required)]
    pub error: Option<String>,
    /// Who asked for it; null for Meridian itself
    #[schema(required)]
    pub actor: Option<String>,
    /// For their picture; null for Meridian itself
    #[schema(required)]
    pub actor_email: Option<String>,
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
    /// The log lost its start to the 1 MiB kept: log is the end of it.
    pub truncated: bool,
    pub deployment: Deployment,
    /// How many days ClickHouse keeps logs.
    pub log_days: i64,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct RecentDeployment {
    pub id: Uuid,
    #[schema(inline)]
    pub kind: Kind,
    /// Null for an image deployment.
    #[schema(required)]
    pub commit_sha: Option<String>,
    /// That commit's message's first line.
    #[schema(required)]
    pub commit_message: Option<String>,
    /// Null until a build pushes one.
    #[schema(required)]
    pub image: Option<String>,
    pub status: Status,
    #[schema(required)]
    pub error: Option<String>,
    /// Who asked for it; null for Meridian itself
    #[schema(required)]
    pub actor: Option<String>,
    /// For their picture; null for Meridian itself
    #[schema(required)]
    pub actor_email: Option<String>,
    #[serde(with = "time::serde::rfc3339")]
    pub created_at: OffsetDateTime,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub started_at: Option<OffsetDateTime>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub finished_at: Option<OffsetDateTime>,
    pub service: NamedRef,
    pub project: NamedRef,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct RecentDeploymentList {
    pub deployments: Vec<RecentDeployment>,
}

// The handler checks both, so a wrong value is a form error under its name.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct ListRecentDeploymentsParams {
    /// Comma list of statuses
    #[serde(default)]
    pub status: String,
    #[param(minimum = 1, maximum = 100)]
    pub limit: Option<i64>,
}
