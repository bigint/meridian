//! Follows containers' logs while somebody reads them, one tail per
//! container, each with its own lease. A tail lease starts a tail or
//! extends it; a sweep a second stops the ones whose lease lapsed, and with
//! them their Docker streams. Everything slow happens in the tails' own
//! tasks, so the tailer never waits on Docker.

use std::collections::HashMap;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use meridian_proto::agent::line::{AgentFrame, LogReply, LogsFrame};
use tokio::sync::{mpsc, watch};
use tokio::task::JoinHandle;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;

use super::lease::Lease;
use super::line::TailRequest;
use super::outbox::Outbox;
use super::pacer::Pacer;
use super::tail::{self, TailContext};
use crate::agent::docker::Docker;

/// Containers followed at once.
const MAX_TAILED: usize = 20;
/// How often lapsed leases are noticed.
const SWEEP_EVERY: Duration = Duration::from_secs(1);
/// Followers send at most [`MAX_TAILED`] batches per batch interval, 80 a
/// second, of the 100 log frames a second Meridian takes from an agent.
/// History fetched beside a follow shares this many a second between all
/// fetches, which keeps the total under the cap.
const HISTORY_BATCHES_PER_SECOND: u32 = 10;

/// Why a tail is refused. Meridian shows these.
pub const REFUSED_CAP: &str = "too many containers are being tailed";

pub struct Tailer {
    docker: Docker,
    outbox: Outbox,
    /// `MERIDIAN_LOGS`: with it off, every tail is answered `off`.
    enabled: bool,
    /// The agent's own container, never tailed: its full id or first 12
    /// digits.
    own_id: Option<String>,
    active: HashMap<String, Tail>,
    /// Spaces the batches of every history fetch.
    history: Arc<Pacer>,
    tasks: TaskTracker,
}

/// One followed container.
struct Tail {
    lease: Lease,
    stop: CancellationToken,
    task: JoinHandle<()>,
    /// A history fetch is in flight; at most one runs per container.
    fetching: Arc<AtomicBool>,
    /// True once the container is accepted.
    admitted: watch::Receiver<bool>,
    context: TailContext,
}

impl Tailer {
    pub fn new(docker: Docker, outbox: Outbox, enabled: bool, own_id: Option<String>) -> Self {
        Self {
            docker,
            outbox,
            enabled,
            own_id,
            active: HashMap::new(),
            history: Arc::new(Pacer::new(
                Duration::from_secs(1) / HISTORY_BATCHES_PER_SECOND,
            )),
            tasks: TaskTracker::new(),
        }
    }

    /// Handles tail leases and expires them until `shutdown`, then waits
    /// for every stream it started to close.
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
                Some(request) = tails.recv() => self.handle(request, &shutdown).await,
                _ = sweep.tick() => self.sweep(),
            }
        }
        for tail in self.active.values() {
            tail.stop.cancel();
        }
        self.tasks.close();
        self.tasks.wait().await;
    }

    /// The lease rule per container, as the sampler has it for the host:
    /// `until = max(until, now + min(seconds, 120 s))`.
    async fn handle(&mut self, request: TailRequest, shutdown: &CancellationToken) {
        if !self.enabled {
            let reply = LogReply {
                container: request.container,
                off: true,
                refused: String::new(),
            };
            self.outbox
                .send(&AgentFrame::Logs(LogsFrame::Reply(reply)))
                .await;
            return;
        }
        if request.seconds == 0 {
            return;
        }
        // A tail that ended or lapsed must not count against the cap, and a
        // new lease starts it afresh.
        self.sweep();

        if let Some(tail) = self.active.get_mut(&request.container) {
            tail.lease.watch(request.seconds);
            // Already following: history is a separate, one-shot read, and
            // the follow itself is never touched.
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
        if self.active.len() >= MAX_TAILED {
            tail::refuse(&self.outbox, &request.container, REFUSED_CAP).await;
            return;
        }

        let stop = shutdown.child_token();
        let context = TailContext {
            docker: self.docker.clone(),
            outbox: self.outbox.clone(),
            id: request.container.clone(),
            stop: stop.clone(),
            history: Arc::clone(&self.history),
        };
        let (admit, admitted) = watch::channel(false);
        let task = self.tasks.spawn(tail::follow(
            context.clone(),
            request.backlog,
            self.own_id.clone(),
            admit,
        ));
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

    /// Stops the tails whose lease lapsed or that ended.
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
