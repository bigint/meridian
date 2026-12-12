use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use ts_rs::TS;
use uuid::Uuid;

use super::common::NamedRef;
use crate::deployments::{Kind, Status};

#[derive(Debug, Clone, Serialize, TS)]
pub struct Deployment {
    pub id: Uuid,
    pub service_id: Uuid,
    pub kind: Kind,
    pub commit_sha: Option<String>,
    /// That commit's message's first line.
    pub commit_message: Option<String>,
    /// `owner/name`; null for an image deployment.
    pub repo: Option<String>,
    pub branch: Option<String>,
    /// Null until a build pushes one.
    pub image: Option<String>,
    /// It has one, and its builder's registry hasn't given it up.
    pub image_available: bool,
    pub status: Status,
    pub error: Option<String>,
    /// Who asked for it; null for Meridian itself
    pub actor: Option<String>,
    /// For their picture; null for Meridian itself
    pub actor_email: Option<String>,
    #[serde(with = "time::serde::rfc3339")]
    #[ts(as = "String")]
    pub created_at: OffsetDateTime,
    #[serde(with = "time::serde::rfc3339::option")]
    #[ts(as = "Option<String>")]
    pub started_at: Option<OffsetDateTime>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[ts(as = "Option<String>")]
    pub finished_at: Option<OffsetDateTime>,
}

// The service's last 50, newest first.
#[derive(Debug, Clone, Serialize, TS)]
pub struct DeploymentList {
    pub deployments: Vec<Deployment>,
}

/// Each of a project's services' newest deployment; a service with none
/// isn't in it.
#[derive(Debug, Clone, Serialize, TS)]
pub struct LatestDeployments {
    pub deployments: Vec<Deployment>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct BuildLog {
    pub log: String,
    /// The log lost its start to the 1 MiB kept: log is the end of it.
    pub truncated: bool,
    pub deployment: Deployment,
    /// How many days ClickHouse keeps logs.
    pub log_days: i64,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct RecentDeployment {
    pub id: Uuid,
    pub kind: Kind,
    pub commit_sha: Option<String>,
    /// That commit's message's first line.
    pub commit_message: Option<String>,
    /// Null until a build pushes one.
    pub image: Option<String>,
    pub status: Status,
    pub error: Option<String>,
    /// Who asked for it; null for Meridian itself
    pub actor: Option<String>,
    /// For their picture; null for Meridian itself
    pub actor_email: Option<String>,
    #[serde(with = "time::serde::rfc3339")]
    #[ts(as = "String")]
    pub created_at: OffsetDateTime,
    #[serde(with = "time::serde::rfc3339::option")]
    #[ts(as = "Option<String>")]
    pub started_at: Option<OffsetDateTime>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[ts(as = "Option<String>")]
    pub finished_at: Option<OffsetDateTime>,
    pub service: NamedRef,
    pub project: NamedRef,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct RecentDeploymentList {
    pub deployments: Vec<RecentDeployment>,
}

// The handler checks both, so a wrong value is a form error under its name.
#[derive(Debug, Clone, Deserialize, TS)]
pub struct ListRecentDeploymentsParams {
    /// Comma list of statuses
    #[serde(default)]
    #[ts(optional = nullable)]
    pub status: String,
    #[ts(optional = nullable)]
    pub limit: Option<i64>,
}
