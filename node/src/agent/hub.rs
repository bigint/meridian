//! Stats streams stay open only while someone watches; history takes its own one-shot samples.

use std::collections::{BTreeMap, HashMap, HashSet};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use futures_util::{FutureExt as _, StreamExt as _};
use meridian_proto::agent::line::ContainerStats;
use meridian_proto::runtime::report;
use tokio::sync::watch;
use tokio::task::JoinHandle;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::{CancellationToken, DropGuard};

use crate::agent::containers::classify;
use crate::docker::{Counters, DockerError, Engine, State, Summary};

const RECONCILE_EVERY: Duration = Duration::from_secs(5);
/// So a stalled container never shows frozen numbers.
const STALE_AFTER: Duration = Duration::from_secs(5);
/// Containers streamed at once.
const MAX_LIVE_CONTAINERS: usize = 500;

pub type Streams = BTreeMap<String, watch::Receiver<Samples>>;

#[derive(Debug, Clone)]
pub struct StatsHub {
    docker: Engine,
    shared: Arc<Shared>,
}

#[derive(Debug)]
struct Shared {
    /// A mutex, as a user leaves from `Drop`, which can't await; never held across an await.
    users: Mutex<Users>,
    streams: watch::Sender<Arc<Streams>>,
}

#[derive(Debug, Default)]
struct Users {
    count: usize,
    window: Option<CancellationToken>,
}

#[derive(Debug)]
pub struct HubLease {
    shared: Arc<Shared>,
}

impl StatsHub {
    pub fn new(docker: Engine) -> Self {
        let (streams, _) = watch::channel(Arc::default());
        Self {
            docker,
            shared: Arc::new(Shared {
                users: Mutex::new(Users::default()),
                streams,
            }),
        }
    }

    pub fn acquire(&self) -> HubLease {
        let mut users = self.shared.lock();
        users.count += 1;
        if users.window.is_none() {
            let window = CancellationToken::new();
            users.window = Some(window.clone());
            tokio::spawn(reconcile_loop(
                self.docker.clone(),
                Arc::clone(&self.shared),
                window,
            ));
        }
        HubLease {
            shared: Arc::clone(&self.shared),
        }
    }

    pub fn streams(&self) -> Arc<Streams> {
        Arc::clone(&self.shared.streams.borrow())
    }
}

impl Shared {
    fn lock(&self) -> MutexGuard<'_, Users> {
        self.users.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Skipped if `window` has ended meanwhile: the hub is closed, or open for a newer window.
    fn publish(&self, window: &CancellationToken, streams: Streams) {
        let _users = self.lock();
        if !window.is_cancelled() {
            self.streams.send_replace(Arc::new(streams));
        }
    }
}

impl Drop for HubLease {
    fn drop(&mut self) {
        let mut users = self.shared.lock();
        users.count = users.count.saturating_sub(1);
        if users.count == 0
            && let Some(window) = users.window.take()
        {
            // And every stats stream with it.
            window.cancel();
            self.shared.streams.send_replace(Arc::default());
        }
    }
}

#[derive(Debug, Default)]
pub struct Samples {
    prev: Option<Counters>,
    cur: Option<Counters>,
    arrived: Option<Instant>,
}

impl Samples {
    fn push(&mut self, counters: Counters) {
        self.prev = self.cur.replace(counters);
        self.arrived = Some(Instant::now());
    }

    fn fresh(&self, now: Instant) -> bool {
        self.arrived
            .is_some_and(|arrived| now.saturating_duration_since(arrived) <= STALE_AFTER)
    }

    pub fn frame(&self, id: &str, now: Instant) -> Option<ContainerStats> {
        match (self.prev, self.cur) {
            (Some(prev), Some(cur)) if self.fresh(now) => cur.since(&prev).map(|r| r.frame(id)),
            _ => None,
        }
    }
}

struct Stream {
    _stop: DropGuard,
    task: JoinHandle<Result<(), DockerError>>,
    samples: watch::Receiver<Samples>,
}

async fn reconcile_loop(docker: Engine, shared: Arc<Shared>, window: CancellationToken) {
    let mut streams = HashMap::new();
    let mut ticker = tokio::time::interval(RECONCILE_EVERY);
    ticker.set_missed_tick_behavior(MissedTickBehavior::Delay);
    loop {
        tokio::select! {
            () = window.cancelled() => return,
            _ = ticker.tick() => {}
        }
        reconcile(&docker, &window, &mut streams).await;
        let published = streams
            .iter()
            .map(|(id, stream): (&String, &Stream)| (id.clone(), stream.samples.clone()))
            .collect();
        shared.publish(&window, published);
    }
}

async fn reconcile(
    docker: &Engine,
    window: &CancellationToken,
    streams: &mut HashMap<String, Stream>,
) {
    let listed = tokio::select! {
        () = window.cancelled() => return,
        listed = docker.list_all() => listed,
    };
    let listed = match listed {
        Ok(listed) => listed,
        Err(err) => {
            tracing::warn!(error = report(&err), "stats: cannot list containers");
            return;
        }
    };
    let want = live_ids(&listed);

    let mut failed = 0;
    let mut first_error = None;
    let ids: Vec<String> = streams.keys().cloned().collect();
    for id in ids {
        let wanted = want.contains(&id);
        if wanted
            && streams
                .get(&id)
                .is_some_and(|stream| !stream.task.is_finished())
        {
            continue;
        }
        // A wanted one is restarted just below.
        let Some(stream) = streams.remove(&id) else {
            continue;
        };
        if wanted
            && let Some(Ok(Err(err))) = stream.task.now_or_never()
            && !err.not_found()
        {
            failed += 1;
            first_error.get_or_insert_with(|| report(&err));
        }
    }
    for id in want {
        streams
            .entry(id.clone())
            .or_insert_with(|| start_stream(docker, &id, window));
    }
    if let Some(first_error) = first_error {
        tracing::warn!(
            streams = failed,
            first_error,
            "stats: streams ended early and are being restarted"
        );
    }
}

fn live_ids(listed: &[Summary]) -> HashSet<String> {
    let mut ids: Vec<&str> = listed
        .iter()
        .filter(|c| c.state == State::Running && classify(&c.labels).is_some())
        .map(|c| c.id.as_str())
        .collect();
    ids.sort_unstable();
    ids.into_iter()
        .take(MAX_LIVE_CONTAINERS)
        .map(str::to_owned)
        .collect()
}

fn start_stream(docker: &Engine, id: &str, window: &CancellationToken) -> Stream {
    let stop = window.child_token();
    let (tx, samples) = watch::channel(Samples::default());
    let stats = docker.stats(id);
    let cancelled = stop.clone();
    let task = tokio::spawn(async move {
        let mut stats = std::pin::pin!(stats);
        loop {
            let sample = tokio::select! {
                () = cancelled.cancelled() => return Ok(()),
                sample = stats.next() => sample,
            };
            match sample {
                // The container stopped.
                None => return Ok(()),
                Some(Err(err)) => return Err(err),
                Some(Ok(Some(counters))) => tx.send_modify(|samples| samples.push(counters)),
                Some(Ok(None)) => {}
            }
        }
    });
    Stream {
        _stop: stop.drop_guard(),
        task,
        samples,
    }
}
