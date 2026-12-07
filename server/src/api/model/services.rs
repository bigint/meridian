use serde::{Deserialize, Serialize};
use utoipa::{IntoParams, ToSchema};
use uuid::Uuid;

use super::common::{NamedRef, StringMap};
use super::deployments::Deployment;
use crate::deployments::Status;
use crate::service::{Settings, Source};

// The schema of `node::RestartPolicy`; proto has no utoipa.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, ToSchema)]
#[serde(rename_all = "kebab-case")]
pub enum RestartPolicy {
    No,
    OnFailure,
    Always,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ServiceSummary {
    pub id: Uuid,
    pub name: String,
    pub source: Source,
    /// The newest deployment's status; null before the first
    #[schema(required)]
    pub status: Option<Status>,
    /// The first domain added.
    #[schema(required)]
    pub domain: Option<String>,
    /// The port it listens on, at its private name too.
    pub port: i64,
    /// Whether it keeps a volume, and so runs on one node.
    pub volume: bool,
}

// No `Debug`: the registry's password is a secret.
#[derive(Clone, Deserialize, ToSchema)]
pub struct ServiceInput {
    #[serde(default)]
    #[schema(required)]
    pub name: String,
    pub source: Source,
    /// Meridian sets PORT to it; 8080 when left out.
    #[serde(default)]
    pub port: Option<i64>,
    /// For an image from a private registry, what it takes to pull it.
    #[serde(default)]
    pub registry: Option<RegistryCredentials>,
}

// No `Debug`: the password is a secret.
#[derive(Clone, Deserialize, ToSchema)]
pub struct RegistryCredentials {
    pub username: String,
    /// Or a token, such as a GitHub token that can read packages for GHCR.
    pub password: String,
}

/// Used only for an image on this registry; the password is never answered.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct RegistrySignIn {
    /// Its host, and port, in lower case; Docker Hub is `docker.io`.
    pub registry: String,
    pub username: String,
}

#[derive(Debug, Clone, Copy, Serialize, ToSchema)]
pub struct ServiceCreated {
    pub id: Uuid,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ServiceDetail {
    pub id: Uuid,
    pub name: String,
    pub project: NamedRef,
    /// How many variables it has. Their values are never part of this answer.
    pub variables_count: i64,
    pub settings: Settings,
    #[schema(required)]
    pub draft: Option<Settings>,
    /// Draft settings changed, plus one for staged nodes, plus one for changed variables.
    pub pending_changes: usize,
    /// Variables changed since the newest deployment; counts as a pending change.
    pub variables_changed: bool,
    #[schema(required)]
    pub active: Option<Deployment>,
    pub auto_deploy_paused: bool,
    /// The first of domains.
    #[schema(required)]
    pub domain: Option<String>,
    /// In the order they were added.
    pub domains: Vec<String>,
    /// The credentials its image is pulled with from a private registry.
    #[schema(required)]
    pub registry: Option<RegistrySignIn>,
    /// One by default, picked on the first deploy; none before then.
    pub node_ids: Vec<Uuid>,
    /// Take over `node_ids` on the next apply; null when none are staged.
    #[schema(required)]
    pub draft_node_ids: Option<Vec<Uuid>>,
    /// Live nodes its current deployment runs on; with a volume only the first.
    pub nodes: Vec<NamedRef>,
}

#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct ServiceNodesInput {
    /// Live nodes: at least one, and only one for a service with a volume.
    pub node_ids: Vec<Uuid>,
}

#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct DraftInput {
    pub settings: Settings,
}

// No `Debug`: the values are secrets.
#[derive(Clone, Serialize, Deserialize, ToSchema)]
pub struct Variables {
    pub vars: StringMap,
}

#[derive(Debug, Clone, Copy, Deserialize, ToSchema)]
pub struct AutoDeployInput {
    pub paused: bool,
}

#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct DomainInput {
    /// Such as shop.example.com.
    pub name: String,
}

#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Path)]
pub struct RemoveServiceDomainParams {
    pub id: Uuid,
    pub name: String,
}
