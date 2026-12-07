//! Everything slow happens in the tails' own tasks, so the tailer never waits on Docker.

use std::collections::HashMap;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use tokio::sync::{mpsc, watch};
use tokio::task::JoinHandle;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;

use super::lease::Lease;
use super::line::TailRequest;
use super::outbox::Outbox;
use super::tail::{self, TailContext};
use crate::agent::docker::Docker;

const SWEEP_EVERY: Duration = Duration::from_secs(1);

pub struct Tailer {
    docker: Docker,
    outbox: Outbox,
    active: HashMap<String, Tail>,
    tasks: TaskTracker,
}

struct Tail {
    lease: Lease,
    stop: CancellationToken,
    task: JoinHandle<()>,
    /// At most one history fetch runs per container.
    fetching: Arc<AtomicBool>,
    admitted: watch::Receiver<bool>,
    context: TailContext,
}

impl Tailer {
    pub fn new(docker: Docker, outbox: Outbox) -> Self {
        Self {
            docker,
            outbox,
            active: HashMap::new(),
            tasks: TaskTracker::new(),
        }
    }

    pub async fn run(
        mut self,
        mut tails: mpsc::Receiver<TailRequest>,
        shutdown: CancellationToken,
    ) {
        let mut sweep = tokio::time::interval_at(Instant::now() + SWEEP_EVERY, SWEEP_EVERY);
        sweep.set_missed_tick_behavior(MissedTickBehavior::Delay);
        loop {
            tokio::select! {
                () = shutdown.cancelled() => break,
                Some(request) = tails.recv() => self.handle(request, &shutdown),
                _ = sweep.tick() => self.sweep(),
            }
        }
        for tail in self.active.values() {
            tail.stop.cancel();
        }
        self.tasks.close();
        self.tasks.wait().await;
    }

    fn handle(&mut self, request: TailRequest, shutdown: &CancellationToken) {
        if request.seconds == 0 {
            return;
        }
        // A tail that ended or lapsed is started afresh by a new lease.
        self.sweep();

        if let Some(tail) = self.active.get_mut(&request.container) {
            tail.lease.watch(request.seconds);
            // Already following: history is a separate one-shot read; the follow is never touched.
            if request.backlog > 0 && !tail.fetching.swap(true, Ordering::AcqRel) {
                self.tasks.spawn(tail::fetch_backlog(
                    tail.context.clone(),
                    request.backlog,
                    tail.admitted.clone(),
                    Arc::clone(&tail.fetching),
                ));
            }
            return;
        }

        let stop = shutdown.child_token();
        let context = TailContext {
            docker: self.docker.clone(),
            outbox: self.outbox.clone(),
            id: request.container.clone(),
            stop: stop.clone(),
        };
        let (admit, admitted) = watch::channel(false);
        let task = self
            .tasks
            .spawn(tail::follow(context.clone(), request.backlog, admit));
        let mut lease = Lease::default();
        lease.watch(request.seconds);
        self.active.insert(
            request.container,
            Tail {
                lease,
                stop,
                task,
                fetching: Arc::new(AtomicBool::new(false)),
                admitted,
                context,
            },
        );
    }

    fn sweep(&mut self) {
        self.active.retain(|_, tail| {
            let keep = !tail.task.is_finished() && tail.lease.live();
            if !keep {
                tail.stop.cancel();
            }
            keep
        });
    }
}
