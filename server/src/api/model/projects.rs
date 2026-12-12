use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use ts_rs::TS;
use uuid::Uuid;

use super::services::ServiceSummary;
use crate::deployments::Status;

#[derive(Debug, Clone, Serialize, TS)]
pub struct Project {
    pub id: Uuid,
    pub name: String,
    pub services_count: i64,
    /// Of any service and status; absent when none.
    #[serde(skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub last_deploy: Option<LastDeploy>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct LastDeploy {
    pub id: Uuid,
    pub service_name: String,
    pub status: Status,
    #[serde(with = "time::serde::rfc3339")]
    #[ts(as = "String")]
    pub created_at: OffsetDateTime,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct ProjectList {
    pub projects: Vec<Project>,
}

// A missing name reads as blank, which the handler refuses.
#[derive(Debug, Clone, Deserialize, TS)]
pub struct ProjectInput {
    #[serde(default)]
    pub name: String,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct ProjectDetail {
    pub id: Uuid,
    pub name: String,
    #[serde(with = "time::serde::rfc3339")]
    #[ts(as = "String")]
    pub created_at: OffsetDateTime,
    pub services: Vec<ServiceSummary>,
}

/// One service of a project reaching another at its private name.
#[derive(Debug, Clone, Serialize, TS)]
pub struct ServiceLink {
    /// The service whose variables name the other.
    pub from: Uuid,
    /// The service they name.
    pub to: Uuid,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct ProjectLinks {
    pub links: Vec<ServiceLink>,
}

/// Where cards sit on a project's canvas. Services left out keep theirs.
#[derive(Debug, Clone, Deserialize, TS)]
pub struct ProjectLayoutInput {
    pub positions: Vec<ServicePosition>,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct ServicePosition {
    pub service_id: Uuid,
    pub x: i32,
    pub y: i32,
}
