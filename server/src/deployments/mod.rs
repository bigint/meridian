mod apply;
pub mod build_log;
mod cancel;
mod queue;
mod retry;
mod rollback;
mod row;
mod trim;
mod variables;
mod volume;

use std::fmt;

use crate::service::VariablesError;

pub use self::apply::{Head, Pulled, apply, build_source, deploy_latest, pull_latest, redeploy};
pub use self::cancel::cancel;
pub use self::queue::{Request, queue, queue_tx};
pub use self::retry::retry;
pub use self::rollback::rollback;
pub use self::row::{
    Deployment, active, cancel_older_deploying, get, oldest_queued, set_status, with_build_log,
    with_ids,
};
pub use self::trim::trim;
pub use self::variables::{pending_variables, set_variables, variables};
pub use self::volume::{Volume, change_volume};

/// Why a deployment was made.
#[derive(Clone, Copy, Debug, PartialEq, Eq, sqlx::Type, serde::Serialize, ts_rs::TS)]
#[sqlx(type_name = "text", rename_all = "lowercase")]
#[serde(rename_all = "lowercase")]
#[ts(rename = "DeploymentKind")]
pub enum Kind {
    /// A new commit on the branch.
    Push,
    /// Made, applied, deployed the newest commit, or resumed auto-deploy.
    Manual,
    Rollback,
    /// Deployed again as set, or a retried build.
    Redeploy,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, sqlx::Type, serde::Serialize, ts_rs::TS)]
#[sqlx(type_name = "text", rename_all = "lowercase")]
#[serde(rename_all = "lowercase")]
#[ts(rename = "DeploymentStatus")]
pub enum Status {
    /// Waiting for a builder.
    Queued,
    Building,
    /// Has an image; its nodes are starting it.
    Deploying,
    Active,
    Failed,
    /// Cancelled, or a newer one went out first: it never ran.
    Cancelled,
    /// Went live, then a newer deployment replaced it.
    Removed,
}

impl Status {
    pub const ALL: [Self; 7] = [
        Self::Queued,
        Self::Building,
        Self::Deploying,
        Self::Active,
        Self::Failed,
        Self::Cancelled,
        Self::Removed,
    ];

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
    #[error("deployments: no image to roll back to")]
    NoImage,
    #[error("deployments: nothing to apply")]
    NothingToApply,
    #[error("deployments: not cancellable")]
    NotCancellable,
    #[error("deployments: not retryable")]
    NotRetryable,
    #[error("deployments: not built from a repository")]
    NotRepository,
    #[error("deployments: runs no image")]
    NotImage,
    #[error("deployments: the source changed")]
    SourceChanged,
    #[error("deployments")]
    Store(#[from] sqlx::Error),
    #[error("deployments")]
    Variables(#[from] VariablesError),
}

pub fn skip_ci(message: &str) -> bool {
    let m = message.to_lowercase();
    ["[skip ci]", "[ci skip]", "[skip deploy]"]
        .iter()
        .any(|tag| m.contains(tag))
}

fn first_line(message: &str) -> Option<&str> {
    Some(message.lines().next()?.trim()).filter(|line| !line.is_empty())
}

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
