//! The contract between Meridian and `kaji build`: a builder claims the oldest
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
//! - `POST /agent/builds/{id}/finish`: a [`BuildResult`]. 409 when the
//!   build had already stopped building, which changes nothing.
//!
//! Refusals carry `{"error": "<message>"}`; 401 is a bad token, 403 a server
//! that isn't a builder, 404 a build this builder didn't claim.

use serde::{Deserialize, Serialize};

/// Where a builder claims its next build.
pub const CLAIM_PATH: &str = "/agent/builds/claim";

/// Where a builder fetches build `id`'s source.
pub fn source_path(id: i64) -> String {
    format!("/agent/builds/{id}/source")
}

/// Where a builder appends to build `id`'s log.
pub fn log_path(id: i64) -> String {
    format!("/agent/builds/{id}/log")
}

/// Where a builder says how build `id` ended.
pub fn finish_path(id: i64) -> String {
    format!("/agent/builds/{id}/finish")
}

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
/// The most of a [`BuildResult::error`] a builder sends and Meridian keeps;
/// longer errors are cut between characters.
pub const MAX_ERROR_BYTES: usize = 4 << 10;

/// One build a builder claimed: a deployment's commit to build and push as
/// `image`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct BuildJob {
    /// The deployment's id, which the build paths take.
    pub id: i64,
    /// The GitHub repository, `owner/name`.
    pub repo: String,
    /// The commit to build, a full SHA.
    pub commit: String,
    /// The directory inside the repository to build from; empty for its root.
    pub root_dir: String,
    /// Railpack's build command; empty for its own.
    pub build_command: String,
    /// Railpack's start command; empty for its own.
    pub start_command: String,
    /// Where to push: `<builder mesh ip>:5000/<project>-<service>:d<id>`.
    pub image: String,
}

/// How a build ended: the pushed image's digest, or why it failed.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct BuildResult {
    /// `sha256:…` of the pushed image; empty when the build failed.
    pub digest: String,
    /// Why the build failed; empty when it succeeded.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub error: String,
}

impl BuildResult {
    /// A build that pushed its image as `digest`.
    pub fn pushed(digest: impl Into<String>) -> Self {
        Self {
            digest: digest.into(),
            error: String::new(),
        }
    }

    /// A build that failed. The caller cuts `error` to [`MAX_ERROR_BYTES`].
    pub fn failed(error: impl Into<String>) -> Self {
        Self {
            digest: String::new(),
            error: error.into(),
        }
    }
}
