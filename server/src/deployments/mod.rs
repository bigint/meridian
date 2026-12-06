//! Deployments: a service's settings and variables as they were when someone
//! pushed, deployed or rolled back, on their way to running.
//!
//! A repository service's deployment is queued for a builder, which moves it
//! to building and, with an image, to deploying; an image service's goes
//! straight to deploying. Its nodes' reports then make it active, or failed
//! (`desired`).
//! Each deployment seals the service's variables as they were, so a rollback
//! runs exactly what ran before.
//!
//! The endpoints are in `api::projects`, `api::services` and `api::domains`;
//! the deploy rate limit is `Auth::deploys`, keyed by `api::ClientIp`.
//! Where a deployment runs is `placement`.

mod apply;
mod cancel;
mod queue;
mod retry;
mod rollback;
mod row;
mod trim;
mod variables;

use std::fmt;

use crate::service::VariablesError;

pub use self::apply::{Head, Pulled, apply, build_source, deploy_latest, pull_latest, redeploy};
pub use self::cancel::cancel;
pub use self::queue::{Request, queue, queue_tx};
pub use self::retry::retry;
pub use self::rollback::rollback;
pub use self::row::{
    Deployment, active, cancel_older_deploying, current, get, oldest_queued, set_status,
    with_build_log,
};
pub use self::trim::trim;
pub use self::variables::{pending_variables, set_variables, variables};

/// Why a deployment was made.
#[derive(Clone, Copy, Debug, PartialEq, Eq, sqlx::Type)]
#[sqlx(type_name = "text", rename_all = "lowercase")]
pub enum Kind {
    /// A new commit on the branch.
    Push,
    /// Someone made the service, applied changes, deployed the branch's
    /// newest commit, or resumed auto-deploy.
    Manual,
    Rollback,
    /// Someone deployed the service again as it is set, or retried a build.
    Redeploy,
}

/// Where a deployment stands.
#[derive(Clone, Copy, Debug, PartialEq, Eq, sqlx::Type)]
#[sqlx(type_name = "text", rename_all = "lowercase")]
pub enum Status {
    /// Waiting for a builder.
    Queued,
    Building,
    /// It has an image, and its nodes are starting it.
    Deploying,
    /// It runs.
    Active,
    Failed,
    /// Someone cancelled it, or a newer deployment went out before it went
    /// live: it never ran.
    Cancelled,
    /// It went live, and a newer deployment replaced it.
    Removed,
}

impl Status {
    /// Every status, in the order a deployment moves through them.
    pub const ALL: [Self; 7] = [
        Self::Queued,
        Self::Building,
        Self::Deploying,
        Self::Active,
        Self::Failed,
        Self::Cancelled,
        Self::Removed,
    ];

    /// The status `word` names, as [`Status::as_str`] spells it.
    pub fn parse(word: &str) -> Option<Self> {
        Self::ALL.into_iter().find(|status| status.as_str() == word)
    }

    pub fn as_str(self) -> &'static str {
        match self {
            Self::Queued => "queued",
            Self::Building => "building",
            Self::Deploying => "deploying",
            Self::Active => "active",
            Self::Failed => "failed",
            Self::Cancelled => "cancelled",
            Self::Removed => "removed",
        }
    }
}

impl fmt::Display for Status {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.as_str())
    }
}

#[derive(Debug, thiserror::Error)]
pub enum DeployError {
    #[error("deployments: no such deployment or service")]
    NotFound,
    /// The service has variables, but Meridian has no `MERIDIAN_SECRETS_KEY`
    /// to open them.
    #[error("deployments: variables need MERIDIAN_SECRETS_KEY")]
    NoVault,
    /// A rollback to a deployment that never went live, so no image of it
    /// ever ran, or whose image its builder's registry has since given up.
    #[error("deployments: no image to roll back to")]
    NoImage,
    /// An apply with nothing staged.
    #[error("deployments: nothing to apply")]
    NothingToApply,
    /// A cancel once a deployment is past building.
    #[error("deployments: not cancellable")]
    NotCancellable,
    /// A retry of a deployment that didn't fail and wasn't cancelled, has
    /// no commit of the service's repository and branch to build, or has a
    /// newer deployment on its way or live.
    #[error("deployments: not retryable")]
    NotRetryable,
    /// A build of a branch's newest commit for a service that runs an image.
    #[error("deployments: not built from a repository")]
    NotRepository,
    /// A pull of an image's newest digest for a service built from a
    /// repository.
    #[error("deployments: runs no image")]
    NotImage,
    /// The repository or branch changed after its head was read.
    #[error("deployments: the source changed")]
    SourceChanged,
    #[error("deployments")]
    Store(#[from] sqlx::Error),
    #[error("deployments")]
    Variables(#[from] VariablesError),
}

/// Whether a commit message asks not to deploy.
pub fn skip_ci(message: &str) -> bool {
    let m = message.to_lowercase();
    ["[skip ci]", "[ci skip]", "[skip deploy]"]
        .iter()
        .any(|tag| m.contains(tag))
}

/// A commit message's first line, trimmed: what a deployment keeps, unless
/// it is blank.
fn first_line(message: &str) -> Option<&str> {
    Some(message.lines().next()?.trim()).filter(|line| !line.is_empty())
}

/// The first `max` bytes of `text`, cut between characters: how much of an
/// error a deployment or a unit report keeps.
pub fn truncate(text: &str, max: usize) -> &str {
    if text.len() <= max {
        return text;
    }
    let mut end = max;
    while !text.is_char_boundary(end) {
        end -= 1;
    }
    &text[..end]
}
