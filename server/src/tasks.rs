//! A panic cancels [`Tasks::failed`] and stops the server, so a dead subsystem can't look healthy.

use std::future::Future;
use std::panic::AssertUnwindSafe;

use futures_util::FutureExt as _;
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;

#[derive(Debug, Default)]
pub struct Tasks {
    groups: Vec<Group>,
    failed: CancellationToken,
}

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

    // Groups made later stop earlier.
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

    /// Tasks whose panic stops the server as one of these would.
    pub fn sharing(failed: CancellationToken) -> Self {
        Self {
            groups: Vec::new(),
            failed,
        }
    }

    pub fn failed(&self) -> CancellationToken {
        self.failed.clone()
    }

    pub fn cancel(&self, name: &str) {
        if let Some(group) = self.groups.iter().find(|g| g.name == name) {
            group.cancel.cancel();
        }
    }

    // One shared deadline, so the whole shutdown fits the supervisor's stop timeout.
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
    pub fn token(&self) -> CancellationToken {
        self.cancel.clone()
    }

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
