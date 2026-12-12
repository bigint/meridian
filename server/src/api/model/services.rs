use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use ts_rs::TS;
use uuid::Uuid;

use super::common::{NamedRef, StringMap};
use super::deployments::Deployment;
use crate::deployments::Status;
use crate::service::{Settings, Source};

// The type of `node::RestartPolicy`; proto has no TypeScript derive.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, TS)]
#[serde(rename_all = "kebab-case")]
pub enum RestartPolicy {
    No,
    OnFailure,
    Always,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct ServiceSummary {
    pub id: Uuid,
    pub name: String,
    pub source: Source,
    /// The newest deployment's status; null before the first
    pub status: Option<Status>,
    /// The first domain added.
    pub domain: Option<String>,
    /// Its volume, if it has one; with one it runs on one node.
    pub volume: Option<VolumeSummary>,
    /// Where its card sits on the project's canvas; null until someone moves it.
    pub position: Option<Position>,
    /// Changes staged for its next deploy, as ServiceDetail counts them.
    pub staged: usize,
}

/// A point on a project's canvas, in pixels.
#[derive(Debug, Clone, Copy, Serialize, Deserialize, TS)]
pub struct Position {
    pub x: i32,
    pub y: i32,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct VolumeSummary {
    pub path: String,
    /// What it holds, as last measured; null before the first measurement.
    pub used_bytes: Option<i64>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct VolumeDetail {
    pub path: String,
    /// The node that holds its data; null before the first deploy.
    pub node: Option<NamedRef>,
    /// What it holds, as last measured; null before the first measurement.
    pub used_bytes: Option<i64>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[ts(as = "Option<String>")]
    pub measured_at: Option<OffsetDateTime>,
}

// No `Debug`: the registry's password is a secret.
#[derive(Clone, Deserialize, TS)]
pub struct ServiceInput {
    #[serde(default)]
    pub name: String,
    pub source: Source,
    /// Meridian sets PORT to it; 8080 when left out.
    #[serde(default)]
    #[ts(optional = nullable)]
    pub port: Option<i64>,
    /// For an image from a private registry, what it takes to pull it.
    #[serde(default)]
    #[ts(optional = nullable)]
    pub registry: Option<RegistryCredentials>,
}

// No `Debug`: the password is a secret.
#[derive(Clone, Deserialize, TS)]
pub struct RegistryCredentials {
    pub username: String,
    /// Or a token, such as a GitHub token that can read packages for GHCR.
    pub password: String,
}

/// Used only for an image on this registry; the password is never answered.
#[derive(Debug, Clone, Serialize, TS)]
pub struct RegistrySignIn {
    /// Its host, and port, in lower case; Docker Hub is `docker.io`.
    pub registry: String,
    pub username: String,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct ServiceDetail {
    pub id: Uuid,
    pub name: String,
    pub project: NamedRef,
    /// How many variables it has. Their values are never part of this answer.
    pub variables_count: i64,
    pub settings: Settings,
    pub draft: Option<Settings>,
    /// Draft settings changed, plus one for staged nodes, plus one for changed variables.
    pub pending_changes: usize,
    /// Variables changed since the newest deployment; counts as a pending change.
    pub variables_changed: bool,
    pub active: Option<Deployment>,
    pub auto_deploy_paused: bool,
    /// In the order they were added.
    pub domains: Vec<String>,
    /// The credentials its image is pulled with from a private registry.
    pub registry: Option<RegistrySignIn>,
    /// One by default, picked on the first deploy; none before then.
    pub node_ids: Vec<Uuid>,
    /// Take over `node_ids` on the next apply; null when none are staged.
    pub draft_node_ids: Option<Vec<Uuid>>,
    /// Live nodes its current deployment runs on; with a volume only the first.
    pub nodes: Vec<NamedRef>,
    pub volume: Option<VolumeDetail>,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct ServiceNodesInput {
    /// Live nodes: at least one, and only one for a service with a volume.
    pub node_ids: Vec<Uuid>,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct ServiceProjectInput {
    /// The project to move it to.
    pub project_id: Uuid,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct VolumeInput {
    pub path: String,
    /// The node that keeps it, for a service that runs on more than one.
    #[serde(default)]
    #[ts(optional)]
    pub node_id: Option<Uuid>,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct DraftInput {
    pub settings: Settings,
}

// No `Debug`: the values are secrets.
#[derive(Clone, Serialize, Deserialize, TS)]
pub struct Variables {
    pub vars: StringMap,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct DomainInput {
    /// Such as shop.example.com.
    pub name: String,
}

#[derive(Debug, Clone, Deserialize)]
pub struct RemoveServiceDomainParams {
    pub id: Uuid,
    pub name: String,
}
