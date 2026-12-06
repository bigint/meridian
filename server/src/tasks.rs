//! The server's background work, in named groups that stop in order.
//!
//! Each owner's `spawn` hook takes a group with [`Tasks::group`] and spawns
//! into it; each task gets the group's [`CancellationToken`] and returns
//! when it is cancelled. At shutdown, after HTTP has drained, the groups stop
//! in the reverse of the order they were made, so work that feeds another
//! (the ingest queue feeding the live hub, say) stops before what it feeds.
//!
//! A task that panics would leave its subsystem dead while the process looks
//! healthy, so a panic cancels [`Tasks::failed`]: the server then stops with
//! an error, and its supervisor starts it again.

use std::future::Future;
use std::panic::AssertUnwindSafe;

use futures_util::FutureExt as _;
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;

/// Background tasks by group.
#[derive(Debug, Default)]
pub struct Tasks {
    groups: Vec<Group>,
    /// Cancelled when any task panics.
    failed: CancellationToken,
}

/// Tasks that stop together.
#[derive(Debug)]
pub struct Group {
    name: &'static str,
    cancel: CancellationToken,
    tracker: TaskTracker,
    failed: CancellationToken,
}

impl Tasks {
    pub fn new() -> Self {
        Self::default()
    }

    /// The group named `name`, made now if it is new. Groups made later stop
    /// earlier.
    pub fn group(&mut self, name: &'static str) -> &Group {
        let index = self
            .groups
            .iter()
            .position(|g| g.name == name)
            .unwrap_or_else(|| {
                self.groups.push(Group {
                    name,
                    cancel: CancellationToken::new(),
                    tracker: TaskTracker::new(),
                    failed: self.failed.clone(),
                });
                self.groups.len() - 1
            });
        &self.groups[index]
    }

    /// The token a panic in any task cancels: the server stops on it.
    pub fn failed(&self) -> CancellationToken {
        self.failed.clone()
    }

    /// Cancels the group named `name` without waiting for it, such as the
    /// scheduler before HTTP drains, so no scheduled job starts while
    /// requests finish.
    pub fn cancel(&self, name: &str) {
        if let Some(group) = self.groups.iter().find(|g| g.name == name) {
            group.cancel.cancel();
        }
    }

    /// Stops every group, newest first. They share one `deadline`, so the
    /// whole shutdown fits the supervisor's stop timeout: a group still
    /// running past it is left behind.
    pub async fn shutdown(self, deadline: Instant) {
        for group in self.groups.into_iter().rev() {
            group.cancel.cancel();
            group.tracker.close();
            if tokio::time::timeout_at(deadline, group.tracker.wait())
                .await
                .is_err()
            {
                tracing::error!(
                    group = group.name,
                    "background tasks are still running; going on without them"
                );
            }
        }
    }
}

impl Group {
    /// The token the group's tasks stop on.
    pub fn token(&self) -> CancellationToken {
        self.cancel.clone()
    }

    /// Runs `task` in the group. It should return soon after the group's
    /// token is cancelled. A panic in it stops the server.
    pub fn spawn<F>(&self, task: F)
    where
        F: Future<Output = ()> + Send + 'static,
    {
        let name = self.name;
        let failed = self.failed.clone();
        self.tracker.spawn(async move {
            // The panic hook has logged the panic itself.
            if AssertUnwindSafe(task).catch_unwind().await.is_err() {
                tracing::error!(group = name, "a background task panicked; stopping");
                failed.cancel();
            }
        });
    }
}
