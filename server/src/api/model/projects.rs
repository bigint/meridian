//! Projects: the list, one project and its services.

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::ToSchema;
use uuid::Uuid;

use super::common::NamedRef;
use super::services::ServiceSummary;
use crate::deployments::Status;

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Project {
    pub id: Uuid,
    pub name: String,
    pub services_count: i64,
    #[serde(with = "time::serde::rfc3339")]
    pub created_at: OffsetDateTime,
    /// The project's newest deployment, of any service and status. Absent when it has none, and on the made project's answer.
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub last_deploy: Option<LastDeploy>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct LastDeploy {
    pub id: Uuid,
    pub service: NamedRef,
    pub status: Status,
    #[serde(with = "time::serde::rfc3339")]
    pub created_at: OffsetDateTime,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ProjectList {
    pub projects: Vec<Project>,
}

// A missing name reads as blank, which the handler refuses.
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct ProjectInput {
    #[serde(default)]
    #[schema(required)]
    pub name: String,
}

// What a project's settings change: each part left out stays as it is.
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct ProjectUpdate {
    /// Its new name; its services restart with it.
    #[serde(default)]
    #[schema(nullable = false)]
    pub name: Option<String>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ProjectDetail {
    pub id: Uuid,
    pub name: String,
    #[serde(with = "time::serde::rfc3339")]
    pub created_at: OffsetDateTime,
    pub services: Vec<ServiceSummary>,
}

/// One service of a project reaching another at its private name.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ServiceLink {
    /// The service whose variables name the other.
    pub from: Uuid,
    /// The service they name.
    pub to: Uuid,
    /// The names of the variables that name it, by name. Never their values.
    pub variables: Vec<String>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ProjectLinks {
    pub links: Vec<ServiceLink>,
}
