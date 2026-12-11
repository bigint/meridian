//! Builder protocol: an empty log post is a heartbeat, 409 means stop, and a repeated finish gets 200.

use std::collections::BTreeMap;
use std::fmt;
use std::time::Duration;
use uuid::Uuid;

use serde::{Deserialize, Serialize};

pub const CLAIM_PATH: &str = "/agent/builds/claim";

pub fn source_path(id: Uuid) -> String {
    format!("/agent/builds/{id}/source")
}

pub fn log_path(id: Uuid) -> String {
    format!("/agent/builds/{id}/log")
}

pub fn finish_path(id: Uuid) -> String {
    format!("/agent/builds/{id}/finish")
}

pub const PRUNE_PATH: &str = "/agent/builds/prune";
pub const PRUNED_PATH: &str = "/agent/builds/pruned";

pub const LOG_CONTENT_TYPE: &str = "text/plain; charset=utf-8";
pub const SOURCE_CONTENT_TYPE: &str = "application/gzip";

pub const MAX_LOG_POST: usize = 64 << 10;
pub const MAX_BUILD_LOG_BYTES: usize = 1 << 20;
pub const MAX_FINISH_BYTES: usize = 64 << 10;
/// A builder posts every second, so this much quiet means it died; it also bounds finish retries.
pub const BUILDER_QUIET_AFTER: Duration = Duration::from_mins(10);

pub const COMMIT_SHA_ARG: &str = "MERIDIAN_GIT_COMMIT_SHA";
pub const DEPLOYMENT_ID_ARG: &str = "MERIDIAN_DEPLOYMENT_ID";
/// Kept out of the cache key of steps that mount variables as secrets, or no build would reuse one.
pub const PER_DEPLOYMENT_ARGS: [&str; 2] = [COMMIT_SHA_ARG, DEPLOYMENT_ID_ARG];

/// A full batch means there may be more.
pub const MAX_PRUNE_BATCH: usize = 100;
pub const MAX_PRUNE_REPOSITORIES: usize = 10_000;
pub const MAX_PRUNE_BYTES: usize = 1 << 20;

/// The builds the builder is still running: any other it holds is let go.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ClaimRequest {
    pub running: Vec<Uuid>,
}

#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct BuildJob {
    pub id: Uuid,
    /// Railpack's cache key, so no two services share a cache mount.
    pub service: Uuid,
    pub repo: String,
    pub commit: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub root_dir: Option<String>,
    /// Relative to `root_dir`; none uses its `Dockerfile` if any, else Railpack.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub dockerfile_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub build_command: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub start_command: Option<String>,
    /// The builder pushes on loopback; nodes pull from its private address.
    pub image: String,
    /// Railpack sees all; a Dockerfile sees those it declares with `ARG`, any as a secret.
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub build_args: BTreeMap<String, String>,
}

impl fmt::Debug for BuildJob {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("BuildJob")
            .field("id", &self.id)
            .field("service", &self.service)
            .field("repo", &self.repo)
            .field("commit", &self.commit)
            .field("root_dir", &self.root_dir)
            .field("dockerfile_path", &self.dockerfile_path)
            .field("build_command", &self.build_command)
            .field("start_command", &self.start_command)
            .field("image", &self.image)
            .field("build_args", &self.build_args.keys().collect::<Vec<_>>())
            .finish()
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum BuildResult {
    Pushed { digest: String },
    Failed { error: String },
}

impl BuildResult {
    pub fn pushed(digest: impl Into<String>) -> Self {
        Self::Pushed {
            digest: digest.into(),
        }
    }

    pub fn failed(error: impl Into<String>) -> Self {
        Self::Failed {
            error: error.into(),
        }
    }
}

#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct PruneRequest {
    pub repositories: Vec<String>,
}

#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct PruneList {
    pub images: Vec<PruneImage>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub dead_repositories: Vec<String>,
}

/// Deleted by tag, not manifest, so another deployment's tag on the same digest survives.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct PruneImage {
    pub deployment: Uuid,
    pub repository: String,
    pub tag: String,
}

#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Pruned {
    pub deployments: Vec<Uuid>,
}
