//! Services: making one, its settings and draft, variables, auto-deploy and
//! domains.

use serde::{Deserialize, Serialize};
use utoipa::{IntoParams, ToSchema};
use uuid::Uuid;

use super::common::{NamedRef, StringMap};
use super::deployments::{Deployment, DeploymentStatus};

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum SourceKind {
    Repo,
    Image,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, ToSchema)]
#[serde(rename_all = "kebab-case")]
pub enum RestartPolicy {
    No,
    OnFailure,
    Always,
}

// What a service runs: a repository's branch, built, or an image. The parts
// that don't apply are left out; a blank one sent is none.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, ToSchema)]
pub struct ServiceSource {
    #[schema(inline)]
    pub kind: SourceKind,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub repo: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub branch: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub root_dir: Option<String>,
    /// The Dockerfile to build with, relative to the root directory, which
    /// stays the build's context. None uses the root directory's
    /// `Dockerfile` when it has one, else Railpack.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub dockerfile_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub image: Option<String>,
}

// The handler checks the numbers, so they are as wide as a form can send.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, ToSchema)]
pub struct ServiceRestart {
    #[schema(inline)]
    pub policy: RestartPolicy,
    #[schema(value_type = isize)]
    pub max_retries: i64,
}

// A service's settings, and its draft. Commands, health path and volume
// path it has none of, and no watch paths, are left out; a blank one sent
// is none.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, ToSchema)]
pub struct ServiceSettings {
    pub source: ServiceSource,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub build_command: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub start_command: Option<String>,
    #[schema(value_type = isize)]
    pub port: i64,
    /// The path a new container must answer 2xx or 3xx at, asked for the
    /// service's public domain, before it takes traffic. None waits only
    /// for its port to take connections.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub health_path: Option<String>,
    /// How long a new container has to pass its health check, in seconds:
    /// 1 to 600.
    #[schema(value_type = isize)]
    pub health_timeout: i64,
    pub restart: ServiceRestart,
    pub auto_deploy: bool,
    /// Where the service's volume is mounted in its container, an absolute
    /// path. A service with a volume runs on one node, and a deploy stops
    /// it before starting the new one.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    pub volume_path: Option<String>,
    /// The most memory each of its containers may use, in MiB; 0 for no
    /// limit.
    #[schema(value_type = isize)]
    pub memory_mib: i64,
    /// The most CPU each of its containers may use, in thousandths of a
    /// core (500 is half a core); 0 for no limit.
    #[schema(value_type = isize)]
    pub cpu_millicores: i64,
    /// For a repository service: gitignore-style patterns, `!` before one
    /// to exclude, of the files a push must change to deploy. None is
    /// every file under the root directory.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub watch_paths: Vec<String>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ServiceSummary {
    pub id: Uuid,
    pub name: String,
    pub source: ServiceSource,
    /// The newest deployment's status; null before the first
    #[schema(required)]
    pub status: Option<DeploymentStatus>,
    /// Its public domain: the first one added.
    #[schema(required)]
    pub domain: Option<String>,
}

// A missing name reads as blank, which the handler refuses. No `Debug`:
// the registry's password is a secret.
#[derive(Clone, Deserialize, ToSchema)]
pub struct ServiceInput {
    #[serde(default)]
    #[schema(required)]
    pub name: String,
    pub source: ServiceSource,
    /// The port it listens on, which Meridian sets PORT to; 8080 when
    /// left out.
    #[serde(default)]
    #[schema(value_type = Option<isize>)]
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
    pub deployment_id: Uuid,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ServiceDetail {
    pub id: Uuid,
    pub name: String,
    pub project: NamedRef,
    /// How many variables it has. Their values are never part of this answer.
    #[schema(value_type = isize)]
    pub variables_count: i64,
    pub settings: ServiceSettings,
    #[schema(required)]
    pub draft: Option<ServiceSettings>,
    /// How many settings the draft changes, plus one when nodes are staged, plus one when the variables changed since the newest deployment.
    #[schema(value_type = isize)]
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
    pub settings: ServiceSettings,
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
