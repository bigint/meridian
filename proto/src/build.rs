//! The contract between Meridian and `meridian-builder`: a builder claims the oldest
//! queued deployment, fetches its source through Meridian, streams its log
//! and says how it ended. Every call carries the builder's agent token.
//!
//! - `POST /agent/builds/claim`, no body: 200 with a [`BuildJob`], or 204
//!   when nothing is queued.
//! - `GET /agent/builds/{id}/source`: the commit's tarball, gzipped, streamed
//!   from GitHub so the builder never holds a GitHub token. 409 once the
//!   build is no longer building, 502 when GitHub didn't send it.
//! - `POST /agent/builds/{id}/log`: raw log text, at most [`MAX_LOG_POST`]
//!   bytes. An empty post appends nothing and is the builder's heartbeat.
//!   409 means the build was cancelled or replaced: the builder stops.
//!   Between the tries of its finish, a builder ignores a 409 to its
//!   heartbeat: a try whose answer was lost may have finished the build
//!   already, and only the finish's next try tells.
//! - `POST /agent/builds/{id}/finish`: a [`BuildResult`]. 200 again when
//!   that same result was already recorded, so a retry whose first answer
//!   was lost learns it landed; 409 when the build stopped building some
//!   other way first (cancelled, or failed as quiet), which changes nothing.
//!
//! A build Meridian hears nothing from, no log line and no heartbeat, for
//! [`BUILDER_QUIET_AFTER`] fails: its builder is taken for gone.
//!
//! Between builds, a builder cleans its registry up, as Meridian decides:
//!
//! - `POST /agent/builds/prune`: a [`PruneRequest`], the repositories its
//!   registry holds. 200 with a [`PruneList`]: the deployments' images it
//!   may delete, at most [`MAX_PRUNE_BATCH`], each by its tag, and the
//!   repositories whose service is gone, every tag of which it may delete.
//!   From then on those deployments' images no longer deploy.
//! - `POST /agent/builds/pruned`: a [`Pruned`], the deployments whose
//!   images are gone from the registry. Until a deployment is in one, the
//!   next prune lists it again.
//!
//! Refusals carry `{"error": "<message>"}`; 401 is a bad token, 403 a server
//! that isn't a builder, 404 a build this builder didn't claim.

use std::collections::BTreeMap;
use std::fmt;
use std::time::Duration;
use uuid::Uuid;

use serde::{Deserialize, Serialize};

/// Where a builder claims its next build.
pub const CLAIM_PATH: &str = "/agent/builds/claim";

/// Where a builder fetches build `id`'s source.
pub fn source_path(id: Uuid) -> String {
    format!("/agent/builds/{id}/source")
}

/// Where a builder appends to build `id`'s log.
pub fn log_path(id: Uuid) -> String {
    format!("/agent/builds/{id}/log")
}

/// Where a builder says how build `id` ended.
pub fn finish_path(id: Uuid) -> String {
    format!("/agent/builds/{id}/finish")
}

/// Where a builder asks which images it may delete.
pub const PRUNE_PATH: &str = "/agent/builds/prune";
/// Where a builder says which images it deleted.
pub const PRUNED_PATH: &str = "/agent/builds/pruned";

/// The content type of a log post.
pub const LOG_CONTENT_TYPE: &str = "text/plain; charset=utf-8";
/// The content type of a source tarball.
pub const SOURCE_CONTENT_TYPE: &str = "application/gzip";

/// The most log text one post may carry; Meridian answers 413 past it.
pub const MAX_LOG_POST: usize = 64 << 10;
/// How much of a build's log Meridian keeps: the end. A builder that can't
/// reach Meridian need keep no more than this unsent.
pub const MAX_BUILD_LOG_BYTES: usize = 1 << 20;
/// The largest finish body Meridian reads.
pub const MAX_FINISH_BYTES: usize = 64 << 10;
/// How long a build may go without a log line or a heartbeat from its
/// builder before Meridian fails it. A builder posts every second while it
/// builds, and heartbeats between the tries of its finish, so this is a
/// builder that died or lost the network. It also bounds how long a builder
/// keeps trying its finish: past it, the build has failed anyway.
pub const BUILDER_QUIET_AFTER: Duration = Duration::from_mins(10);

/// The variable Meridian sets to the commit being built.
pub const COMMIT_SHA_ARG: &str = "MERIDIAN_GIT_COMMIT_SHA";
/// The variable Meridian sets to the id of the deployment being built.
pub const DEPLOYMENT_ID_ARG: &str = "MERIDIAN_DEPLOYMENT_ID";
/// The variables Meridian sets for each deployment on its own. A build sees
/// them, but they don't key the cache of a step that mounts the variables
/// as secrets, or no build would ever reuse one: the id differs every time,
/// and a new commit already reruns every step that reads the source it
/// changed.
pub const PER_DEPLOYMENT_ARGS: [&str; 2] = [COMMIT_SHA_ARG, DEPLOYMENT_ID_ARG];

/// The most of a [`BuildResult::error`] a builder sends and Meridian keeps;
/// longer errors are cut between characters.
pub const MAX_ERROR_BYTES: usize = 4 << 10;
/// The most images one [`PruneList`] holds; a full one means there may be
/// more.
pub const MAX_PRUNE_BATCH: usize = 100;
/// The most repositories one [`PruneRequest`] names.
pub const MAX_PRUNE_REPOSITORIES: usize = 10_000;
/// The largest prune or pruned body Meridian reads.
pub const MAX_PRUNE_BYTES: usize = 1 << 20;

/// One build a builder claimed: a deployment's commit to build and push as
/// `image`.
#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct BuildJob {
    /// The deployment's id, which the build paths take.
    pub id: Uuid,
    /// The GitHub repository, `owner/name`.
    pub repo: String,
    /// The commit to build, a full SHA.
    pub commit: String,
    /// The directory inside the repository to build from; none for its root.
    /// It is the build's context.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub root_dir: Option<String>,
    /// The Dockerfile to build with, relative to `root_dir`; empty for
    /// `root_dir`'s own `Dockerfile` when it has one, else Railpack.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub dockerfile_path: Option<String>,
    /// Railpack's build command; none for its own.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub build_command: Option<String>,
    /// Railpack's start command; none for its own.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub start_command: Option<String>,
    /// Where nodes pull it from: `<builder tailnet name>:5000/<project>-<service>:d<id>`;
    /// the builder pushes to its own registry on loopback under the same path.
    pub image: String,
    /// The variables the build sees: the deployment's, and Meridian's own
    /// names for the build. Railpack's steps get every one in their
    /// environment; a Dockerfile gets those it declares with `ARG`, and any
    /// as a secret. Values may be secrets: never log them.
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub build_args: BTreeMap<String, String>,
}

/// Leaves the variables' values out.
impl fmt::Debug for BuildJob {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("BuildJob")
            .field("id", &self.id)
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

/// How a build ended: the pushed image's digest, or why it failed.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum BuildResult {
    /// It pushed its image, `sha256:…`.
    Pushed { digest: String },
    /// It failed, and why. The builder cuts `error` to [`MAX_ERROR_BYTES`].
    Failed { error: String },
}

impl BuildResult {
    /// A build that pushed its image as `digest`.
    pub fn pushed(digest: impl Into<String>) -> Self {
        Self::Pushed {
            digest: digest.into(),
        }
    }

    /// A build that failed. The caller cuts `error` to [`MAX_ERROR_BYTES`].
    pub fn failed(error: impl Into<String>) -> Self {
        Self::Failed {
            error: error.into(),
        }
    }
}

/// What a builder's registry holds, for a prune.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct PruneRequest {
    /// Its repositories, at most [`MAX_PRUNE_REPOSITORIES`]:
    /// `<project>-<service>` each.
    pub repositories: Vec<String>,
}

/// What a builder may delete from its registry.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct PruneList {
    /// Deployments' images, at most [`MAX_PRUNE_BATCH`].
    pub images: Vec<PruneImage>,
    /// Repositories of the request whose service is gone: every tag in them
    /// goes.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub dead_repositories: Vec<String>,
}

/// One deployment's image, to delete by its tag. Deleting the tag, not the
/// manifest, leaves alone another deployment's tag on the same digest; the
/// registry's garbage collector frees the manifest and layers no tag holds.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct PruneImage {
    /// The deployment that built it.
    pub deployment: Uuid,
    /// `<project>-<service>`.
    pub repository: String,
    /// `d<deployment>`.
    pub tag: String,
}

/// The deployments whose images are gone from a builder's registry: deleted,
/// or never there.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Pruned {
    pub deployments: Vec<Uuid>,
}
