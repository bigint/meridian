//! The follower: the logs of every Meridian container on this server to the
//! logs table, and the requests the proxy logs to the http table, while
//! collection runs.
//!
//! Every five seconds it matches Docker's container list: a running
//! container nobody follows gets a stream; a stopped one is read to the end
//! of its log once (it may have run and exited between two looks); a removed
//! one's saved position is forgotten. A stream resumes after the last line
//! Meridian took, or after the last line it handled itself when reopened in
//! the same run; a container never followed is read from its start, at most
//! an hour back. The shipper paces every stream: a source waits while its
//! table is held.

use std::collections::{HashMap, HashSet};
use std::mem;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use futures_util::FutureExt as _;
use meridian_proto::agent::line::LineStream;
use meridian_proto::agent::telemetry::{Ids, LogRow, LogStream, Row, Table};
use meridian_proto::container::{APP_LABEL, APP_PREFIX, PROXY_NAME, ROLE_LABEL, SERVICE_ID_LABEL};
use meridian_proto::duration::format_duration;
use time::format_description::well_known::Rfc3339;
use time::{OffsetDateTime, UtcOffset};
use tokio::sync::watch;
use tokio::task::JoinHandle;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;

use super::budget::ByteBudget;
use super::positions::Positions;
use super::requests::{Requests, Target, Targets, Verdict};
use super::shipper::Shipper;
use crate::agent::containers::{label_ids, short};
use crate::agent::docker::{
    Docker, DockerError, Inspected, Listed, LogError, LogsFrom, fit_message,
};
use crate::agent::live::LINE_OVERHEAD;
use crate::report::report;

const FOLLOW_EVERY: Duration = Duration::from_secs(5);
/// A container never followed is read from its start, but no further back.
const MAX_LOOKBACK: time::Duration = time::Duration::HOUR;
/// Lines a process prints at once can be stamped just before Docker records
/// its start: a container is read from this much earlier.
const START_SLACK: time::Duration = time::Duration::SECOND;
/// After a stream couldn't open, or broke quickly [`MAX_QUICK_BREAKS`] times
/// in a row, it is tried again this much later.
const FOLLOW_RETRY: Duration = Duration::from_secs(60);
/// A stream that broke sooner than this broke quickly.
const QUICK_BREAK: Duration = Duration::from_secs(10);
const MAX_QUICK_BREAKS: u32 = 3;
/// The proxy's targets of containers that are gone are kept this long, so lines
/// read late still find them, and at most this many.
const GONE_TARGET_TTL: Duration = Duration::from_hours(1);
const MAX_GONE_TARGETS: usize = 4096;

/// What a followed container's lines become.
#[derive(Debug, Clone, Copy)]
enum Source {
    /// Rows of the logs table, each carrying the container's ids.
    Logs(Ids),
    /// The proxy's: rows of the http table.
    Http,
}

impl Source {
    fn table(self) -> Table {
        match self {
            Self::Logs(_) => Table::Logs,
            Self::Http => Table::Http,
        }
    }

    /// The source of a container's lines: the proxy's go to http, a meridian-node app's
    /// (a `svc-` app with a role) or any container carrying
    /// `meridian.service` to logs. Anything else, and an app whose service
    /// id can't be read, isn't followed.
    fn of(name: &str, labels: &HashMap<String, String>) -> Option<Self> {
        if name == PROXY_NAME {
            return Some(Self::Http);
        }
        let label = |key: &str| labels.get(key).map_or("", String::as_str);
        let app = label(APP_LABEL).starts_with(APP_PREFIX) && !label(ROLE_LABEL).is_empty();
        if !app && label(SERVICE_ID_LABEL).is_empty() {
            return None;
        }
        let ids = label_ids(labels);
        (ids.service != 0).then_some(Self::Logs(ids))
    }
}

/// What a stream keeps across its reopenings in one run.
#[derive(Debug, Default)]
struct StreamState {
    /// The newest line this run handled.
    last: Option<OffsetDateTime>,
    /// The container's budget.
    budget: ByteBudget,
    /// A failed stream isn't reopened before this.
    retry_at: Option<Instant>,
    /// Quick breaks in a row.
    breaks: u32,
    /// A failure has been logged; logged once until a stream holds.
    warned: bool,
    /// The last stream read to the end of the log with the container
    /// stopped: nothing more comes until it runs again.
    drained: bool,
}

/// What lets lines that ship nothing move the saved position: the newest
/// line queued for Meridian, and the newest skipped or dropped since.
#[derive(Debug, Default)]
struct Marks {
    queued: Option<OffsetDateTime>,
    passed: Option<OffsetDateTime>,
}

/// A stream's marks, shared with the follower, which moves the position.
/// A mutex: the stream writes them as it reads, the follower reads them at
/// each look; never held across an await.
#[derive(Debug, Clone, Default)]
struct SharedMarks(Arc<Mutex<Marks>>);

impl SharedMarks {
    fn lock(&self) -> MutexGuard<'_, Marks> {
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    fn queue(&self, at: OffsetDateTime) {
        let mut marks = self.lock();
        marks.queued = marks.queued.max(Some(at));
    }

    fn pass(&self, at: OffsetDateTime) {
        let mut marks = self.lock();
        marks.passed = marks.passed.max(Some(at));
    }
}

enum Stream {
    Idle(StreamState),
    Running(JoinHandle<StreamState>),
}

/// One followed container.
struct Followed {
    source: Source,
    marks: SharedMarks,
    stream: Stream,
}

/// What a stream's task needs.
#[derive(Clone)]
struct StreamContext {
    docker: Docker,
    shipper: Shipper,
    positions: Positions,
    targets: watch::Receiver<Arc<Targets>>,
    stop: CancellationToken,
}

pub struct Follower {
    docker: Docker,
    shipper: Shipper,
    positions: Positions,
    /// Every container's 12-digit id, with its full id and ids: what the proxy's
    /// targets name.
    targets: watch::Sender<Arc<Targets>>,
    /// Targets the list stopped showing, and since when.
    gone: HashMap<String, (Target, Instant)>,
    followed: HashMap<String, Followed>,
    /// A failed list has been logged.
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

    /// Matches Docker every five seconds until `stop`, then waits for every
    /// stream to stop. Positions are per run: rows queued when a run stops
    /// are emptied with the shipper's queues, so the next run starts from
    /// the saved positions.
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
        // Every stream has stopped: positions the taken batches allow can
        // still move past the lines that shipped nothing.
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
            let Some(source) = Source::of(&container.name, &container.labels) else {
                continue;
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
                continue;
            };
            let running = container.state == "running";
            if running {
                state.drained = false;
            }
            if state.retry_at.is_some_and(|at| now < at) {
                continue;
            }
            // A stopped container is read to its end once; one never
            // started has no lines.
            if !running
                && (state.drained || container.state == "created" || container.state == "removing")
            {
                continue;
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

    /// Publishes what the proxy's lines are filed by: every listed container,
    /// and the ones gone within the hour.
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

/// The stream's state once no task runs it; none while one does.
fn settle(stream: &mut Stream) -> Option<&mut StreamState> {
    if let Stream::Running(task) = stream {
        if !task.is_finished() {
            return None;
        }
        // A task that panicked lost its state: start afresh.
        let state = task.now_or_never().and_then(Result::ok).unwrap_or_default();
        *stream = Stream::Idle(state);
    }
    match stream {
        Stream::Idle(state) => Some(state),
        Stream::Running(_) => None,
    }
}

/// Moves `id`'s saved position past the lines that shipped nothing once
/// every row queued before them is taken (the position has reached the
/// newest queued row), so a restart never reads them again.
fn commit(positions: &Positions, id: &str, marks: &SharedMarks) {
    let (queued, passed) = {
        let marks = marks.lock();
        (marks.queued, marks.passed)
    };
    let Some(passed) = passed else {
        return;
    };
    let position = positions.get(id);
    if position.is_some_and(|position| passed <= position) {
        return;
    }
    if queued.is_some_and(|queued| position.is_none_or(|position| position < queued)) {
        return;
    }
    positions.advance(id, passed);
}

/// Streams one container's lines after its position until Docker ends the
/// stream or the run stops. A line over the container's budget is dropped
/// and counted.
async fn follow(
    cx: StreamContext,
    id: String,
    source: Source,
    marks: SharedMarks,
    mut state: StreamState,
) -> StreamState {
    state.drained = false;
    let inspected = tokio::select! {
        () = cx.stop.cancelled() => return state,
        inspected = cx.docker.inspect(&id) => inspected,
    };
    let inspected = match inspected {
        Ok(inspected) => inspected,
        Err(err) => {
            failed(
                &mut state,
                &id,
                source,
                "cannot inspect the container",
                &err,
            );
            return state;
        }
    };
    let after = state
        .last
        .max(cx.positions.get(&id))
        .unwrap_or_else(|| start_point(&inspected));

    let mut reader = cx.docker.logs(&id, true, LogsFrom::After(after));
    let mut requests = match source {
        Source::Http => Some(Requests::new(cx.docker.clone(), cx.targets.clone())),
        Source::Logs(_) => None,
    };
    let opened = Instant::now();
    let broke = loop {
        let next = tokio::select! {
            () = cx.stop.cancelled() => return state,
            next = reader.next() => next,
        };
        let line = match next {
            None => break None,
            Some(Err(LogError::Open(err))) => {
                failed(&mut state, &id, source, "cannot open the log stream", &err);
                return state;
            }
            Some(Err(LogError::Broke(err))) => break Some(err),
            Some(Ok(line)) => line,
        };
        // Shipped before, or nothing to file it under.
        let Some(at) = line.at.filter(|at| *at > after) else {
            continue;
        };
        state.last = state.last.max(Some(at));
        let ts = at.to_offset(UtcOffset::UTC);
        let cost = line.message.len() + LINE_OVERHEAD;
        let shipped = match (source, &mut requests) {
            (Source::Logs(ids), _) => {
                let row = LogRow {
                    ts,
                    container: id.clone(),
                    ids,
                    stream: match line.stream {
                        LineStream::Out => LogStream::Stdout,
                        LineStream::Err => LogStream::Stderr,
                    },
                    message: fit_message(&line.message),
                };
                ship(
                    &cx,
                    &id,
                    &marks,
                    &mut state.budget,
                    Verdict::Ship(row),
                    at,
                    cost,
                )
                .await
            }
            (Source::Http, Some(requests)) => {
                let verdict = requests.row(ts, &line.message).await;
                ship(&cx, &id, &marks, &mut state.budget, verdict, at, cost).await
            }
            (Source::Http, None) => true,
        };
        if !shipped {
            return state;
        }
    };
    ended(&mut state, &id, source, opened.elapsed(), broke.as_ref());
    state.drained = broke.is_none() && stopped(&cx, &id).await;
    state
}

/// Ships, skips or drops one line; false if the run stopped meanwhile.
async fn ship<R: Row>(
    cx: &StreamContext,
    id: &str,
    marks: &SharedMarks,
    budget: &mut ByteBudget,
    verdict: Verdict<R>,
    at: OffsetDateTime,
    cost: usize,
) -> bool {
    let verdict = match verdict {
        Verdict::Ship(row) if !budget.take(at, cost) => {
            drop(row);
            Verdict::Drop
        }
        verdict => verdict,
    };
    match verdict {
        Verdict::Drop => {
            cx.shipper.dropped(R::TABLE, 1);
            marks.pass(at);
        }
        Verdict::Skip => marks.pass(at),
        Verdict::Ship(row) => {
            marks.queue(at);
            tokio::select! {
                () = cx.stop.cancelled() => return false,
                () = cx.shipper.add_event(&row, (id.to_owned(), at)) => {}
            }
        }
    }
    true
}

/// Whether the container isn't running, or is gone, after its stream
/// ended: then the stream had every line there is.
async fn stopped(cx: &StreamContext, id: &str) -> bool {
    tokio::select! {
        () = cx.stop.cancelled() => false,
        inspected = cx.docker.inspect(id) => match inspected {
            Err(DockerError::NotFound) => true,
            Ok(inspected) => inspected.status != "running",
            Err(_) => false,
        },
    }
}

/// Where a container never followed is read from: a little before it
/// started (or the end of its previous run, if later), and no earlier than
/// an hour ago. That time itself is excluded.
fn start_point(inspected: &Inspected) -> OffsetDateTime {
    let mut from = OffsetDateTime::now_utc() - MAX_LOOKBACK;
    if let Some(started) = docker_time(&inspected.started_at) {
        let mut start = started - START_SLACK;
        if let Some(finished) = docker_time(&inspected.finished_at)
            && finished < started
            && finished > start
        {
            start = finished;
        }
        from = from.max(start);
    }
    from
}

/// One of inspect's times; Docker's zero time isn't one.
fn docker_time(raw: &str) -> Option<OffsetDateTime> {
    OffsetDateTime::parse(raw, &Rfc3339)
        .ok()
        .filter(|at| at.year() > 1)
}

/// Handles a stream Docker closed. One that held, or ended cleanly, clears
/// the failures; one that broke quickly [`MAX_QUICK_BREAKS`] times in a row
/// waits [`FOLLOW_RETRY`]. A cut after a long while (a socket proxy closes
/// idle streams) is only a debug line; other breaks warn once.
fn ended(
    state: &mut StreamState,
    id: &str,
    source: Source,
    lasted: Duration,
    broke: Option<&DockerError>,
) {
    if broke.is_none() || lasted >= QUICK_BREAK {
        state.breaks = 0;
    }
    let Some(err) = broke else {
        if lasted >= FOLLOW_RETRY {
            state.warned = false;
        }
        return;
    };
    if lasted < QUICK_BREAK {
        state.breaks += 1;
        if state.breaks >= MAX_QUICK_BREAKS {
            state.retry_at = Some(Instant::now() + FOLLOW_RETRY);
            state.breaks = 0;
        }
    } else {
        tracing::debug!(
            container = short(id),
            table = %source.table(),
            error = report(err),
            "collect logs: the stream was cut; it reopens at the next check"
        );
        return;
    }
    if !state.warned {
        tracing::warn!(
            container = short(id),
            table = %source.table(),
            error = report(err),
            "collect logs: the stream broke; it reopens at the next check"
        );
        state.warned = true;
    }
}

/// Records a stream that couldn't start: it is tried again after
/// [`FOLLOW_RETRY`], and logged once. A container that is gone is dropped
/// at the next look instead.
fn failed(state: &mut StreamState, id: &str, source: Source, what: &str, err: &DockerError) {
    if matches!(err, DockerError::NotFound) {
        return;
    }
    state.retry_at = Some(Instant::now() + FOLLOW_RETRY);
    if !state.warned {
        tracing::warn!(
            container = short(id),
            table = %source.table(),
            error = report(err),
            retry_in = format_duration(FOLLOW_RETRY),
            "collect logs: {what}"
        );
        state.warned = true;
    }
}
