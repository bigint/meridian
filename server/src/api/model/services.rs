//! Services: making one, its settings and draft, variables, auto-deploy and
//! domains.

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
    /// Its public domain: the first one added.
    #[schema(required)]
    pub domain: Option<String>,
    /// The port it listens on, at its private name too.
    pub port: i64,
    /// Whether it keeps a volume, and so runs on one node.
    pub volume: bool,
}

// A missing name reads as blank, which the handler refuses. No `Debug`:
// the registry's password is a secret.
#[derive(Clone, Deserialize, ToSchema)]
pub struct ServiceInput {
    #[serde(default)]
    #[schema(required)]
    pub name: String,
    pub source: Source,
    /// The port it listens on, which Meridian sets PORT to; 8080 when
    /// left out.
    #[serde(default)]
    pub port: Option<i64>,
    /// For an image from a private registry, what it takes to pull it.
    #[serde(default)]
    pub registry: Option<RegistryCredentials>,
}

// What a private registry takes to pull an image service's image. No
// `Debug`: the password is a secret, never answered.
#[derive(Clone, Deserialize, ToSchema)]
pub struct RegistryCredentials {
    pub username: String,
    /// The password, or a token, such as a GitHub token that can read
    /// packages for GHCR.
    pub password: String,
}

/// The registry an image service's credentials sign in to, and their
/// username; the password is never answered. They sign in only to an image
/// on that registry: one on another is pulled without them.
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
    /// How many settings the draft changes, plus one when nodes are staged, plus one when the variables changed since the newest deployment.
    pub pending_changes: usize,
    /// Whether the variables changed since the newest deployment: one of the pending changes.
    pub variables_changed: bool,
    #[schema(required)]
    pub active: Option<Deployment>,
    pub auto_deploy_paused: bool,
    /// Its public domain: the first of domains.
    #[schema(required)]
    pub domain: Option<String>,
    /// The domains it is served on, in the order they were added.
    pub domains: Vec<String>,
    /// The credentials its image is pulled with from a private registry.
    #[schema(required)]
    pub registry: Option<RegistrySignIn>,
    /// The nodes it is set to run on, by server id, in id order: one by
    /// default, which Meridian picks on its first deploy; none before then.
    pub node_ids: Vec<Uuid>,
    /// The nodes staged for it to run on, by server id, in id order: they
    /// take over `node_ids` on the next apply. Null when none are staged.
    #[schema(required)]
    pub draft_node_ids: Option<Vec<Uuid>>,
    /// The nodes it runs on, in id order: the live ones its current
    /// deployment runs on, or with a volume the first of them alone. Empty
    /// before its first deployment, or with no node to run on.
    pub nodes: Vec<NamedRef>,
}

#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct ServiceNodesInput {
    /// The nodes to run it on, by server id, each a live node: at least
    /// one, and one alone for a service with a volume.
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

// `DELETE /api/services/{id}/domains/{name}`.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Path)]
pub struct RemoveServiceDomainParams {
    pub id: Uuid,
    pub name: String,
}
