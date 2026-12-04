//! The server's background work, in named groups that stop in order.
//!
//! Each owner's `spawn` hook takes a group with [`Tasks::group`] and spawns
//! into it; each task gets the group's [`CancellationToken`] and returns
//! when it is cancelled. At shutdown, after HTTP has drained, the groups stop
//! in the reverse of the order they were made, so work that feeds another
//! (the ingest queue feeding the live hub, say) stops before what it feeds.

use std::future::Future;
use std::time::Duration;

use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;

/// Background tasks by group.
#[derive(Debug, Default)]
pub struct Tasks {
    groups: Vec<Group>,
}

/// Tasks that stop together.
#[derive(Debug)]
pub struct Group {
    name: &'static str,
    cancel: CancellationToken,
    tracker: TaskTracker,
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
                });
                self.groups.len() - 1
            });
        &self.groups[index]
    }

    /// Cancels the group named `name` without waiting for it, such as the
    /// scheduler before HTTP drains, so no scheduled job starts while
    /// requests finish.
    pub fn cancel(&self, name: &str) {
        if let Some(group) = self.groups.iter().find(|g| g.name == name) {
            group.cancel.cancel();
        }
    }

    /// Stops every group, newest first, giving each up to `timeout` to
    /// finish before moving on without it.
    pub async fn shutdown(self, timeout: Duration) {
        for group in self.groups.into_iter().rev() {
            group.cancel.cancel();
            group.tracker.close();
            if tokio::time::timeout(timeout, group.tracker.wait())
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
    /// token is cancelled.
    pub fn spawn<F>(&self, task: F)
    where
        F: Future<Output = ()> + Send + 'static,
    {
        self.tracker.spawn(task);
    }
}
