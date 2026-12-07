mod state;
mod stream;

use std::collections::{HashMap, HashSet};
use std::mem;
use std::sync::Arc;
use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::sync::watch;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;

use super::positions::Positions;
use super::requests::{Target, Targets};
use super::shipper::Shipper;
use crate::agent::containers::{label_ids, short};
use crate::agent::docker::{Docker, Listed};
use state::{Followed, SharedMarks, Source, Stream, StreamState, commit, settle};
use stream::{StreamContext, follow};

const FOLLOW_EVERY: Duration = Duration::from_secs(5);
/// So lines read late still find a gone container's target.
const GONE_TARGET_TTL: Duration = Duration::from_hours(1);
const MAX_GONE_TARGETS: usize = 4096;

pub struct Follower {
    docker: Docker,
    shipper: Shipper,
    positions: Positions,
    targets: watch::Sender<Arc<Targets>>,
    gone: HashMap<String, (Target, Instant)>,
    followed: HashMap<String, Followed>,
    list_warned: bool,
}

impl Follower {
    pub fn new(docker: Docker, shipper: Shipper, positions: Positions) -> Self {
        Self {
            docker,
            shipper,
            positions,
            targets: watch::Sender::new(Arc::default()),
            gone: HashMap::new(),
            followed: HashMap::new(),
            list_warned: false,
        }
    }

    /// Rows queued when a run stops are emptied with the shipper's queues, so the next run starts from the saved positions.
    pub async fn run(mut self, stop: CancellationToken) {
        let streams = TaskTracker::new();
        let mut ticker = tokio::time::interval(FOLLOW_EVERY);
        ticker.set_missed_tick_behavior(MissedTickBehavior::Delay);
        loop {
            tokio::select! {
                () = stop.cancelled() => break,
                _ = ticker.tick() => self.reconcile(&stop, &streams).await,
            }
        }
        streams.close();
        streams.wait().await;
        // Every stream has stopped, so lines that shipped nothing can still move the positions.
        for (id, followed) in &self.followed {
            commit(&self.positions, id, &followed.marks);
        }
    }

    async fn reconcile(&mut self, stop: &CancellationToken, streams: &TaskTracker) {
        let listed = tokio::select! {
            () = stop.cancelled() => return,
            listed = self.docker.list() => listed,
        };
        let listed = match listed {
            Ok(listed) => listed,
            Err(err) => {
                if !self.list_warned {
                    tracing::warn!(error = report(&err), "collect logs: cannot list containers");
                    self.list_warned = true;
                }
                return;
            }
        };
        self.list_warned = false;
        self.publish_targets(&listed);

        let seen: HashSet<&str> = listed.iter().map(|c| c.id.as_str()).collect();
        let now = Instant::now();
        for container in &listed {
            self.look(container, now, stop, streams);
        }
        self.forget_gone(&seen);
    }

    fn look(
        &mut self,
        container: &Listed,
        now: Instant,
        stop: &CancellationToken,
        streams: &TaskTracker,
    ) {
        let Some(source) = Source::of(&container.labels) else {
            return;
        };
        let followed = self
            .followed
            .entry(container.id.clone())
            .or_insert_with(|| Followed {
                source,
                marks: SharedMarks::default(),
                stream: Stream::Idle(StreamState::default()),
            });
        commit(&self.positions, &container.id, &followed.marks);
        let Some(state) = settle(&mut followed.stream) else {
            return;
        };
        let running = container.state == "running";
        if running {
            state.drained = false;
        }
        if state.retry_at.is_some_and(|at| now < at) {
            return;
        }
        // Read a stopped container to its end once (it may have run between looks); one never started has no lines.
        if !running
            && (state.drained || container.state == "created" || container.state == "removing")
        {
            return;
        }
        let state = mem::take(state);
        let context = StreamContext {
            docker: self.docker.clone(),
            shipper: self.shipper.clone(),
            positions: self.positions.clone(),
            targets: self.targets.subscribe(),
            stop: stop.clone(),
        };
        let task = streams.spawn(follow(
            context,
            container.id.clone(),
            followed.source,
            followed.marks.clone(),
            state,
        ));
        followed.stream = Stream::Running(task);
    }

    fn forget_gone(&mut self, seen: &HashSet<&str>) {
        self.followed.retain(|id, followed| {
            seen.contains(id.as_str()) || matches!(followed.stream, Stream::Running(_))
        });
        let gone: Vec<String> = self
            .positions
            .containers()
            .into_iter()
            .filter(|id| !seen.contains(id.as_str()) && !self.followed.contains_key(id))
            .collect();
        if !gone.is_empty() {
            self.positions.forget(&gone);
        }
    }

    fn publish_targets(&mut self, listed: &[Listed]) {
        let now = Instant::now();
        let mut targets: Targets = listed
            .iter()
            .map(|c| {
                let target = Target {
                    id: c.id.clone(),
                    ids: label_ids(&c.labels),
                };
                (short(&c.id).to_owned(), target)
            })
            .collect();
        for (key, target) in self.targets.borrow().iter() {
            if !targets.contains_key(key) && !self.gone.contains_key(key) {
                self.gone.insert(key.clone(), (target.clone(), now));
            }
        }
        self.gone.retain(|key, (_, at)| {
            !targets.contains_key(key) && now.duration_since(*at) <= GONE_TARGET_TTL
        });
        if self.gone.len() > MAX_GONE_TARGETS {
            self.gone.clear();
        }
        for (key, (target, _)) in &self.gone {
            targets.insert(key.clone(), target.clone());
        }
        self.targets.send_replace(Arc::new(targets));
    }
}
