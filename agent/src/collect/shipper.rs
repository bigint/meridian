//! The shipper: collected rows to Meridian's `/agent/telemetry`, per table,
//! in gzipped NDJSON batches of at most [`MAX_BATCH_ROWS`] rows and
//! [`MAX_BATCH_BYTES`], sent [`SHIP_EVERY`] after their first row (or sooner
//! once full), one batch in flight per table.
//!
//! One task owns every queue. Metrics rows never wait: past
//! [`MAX_METRICS_BUFFER`] the oldest are dropped and counted. Log and HTTP
//! rows wait, which pauses their source instead of losing lines, while their
//! table's batch is being retried or [`MAX_EVENTS_PENDING`] is pending: the
//! task simply stops taking them. Rows are taken only between resume and
//! pause; pausing empties every queue and drops the batches in flight.

use std::collections::{BTreeMap, VecDeque};
use std::sync::Arc;
use std::time::Duration;

use meridian_proto::agent::telemetry::{Row, SourceHealth, Table};
use time::OffsetDateTime;
use tokio::sync::{mpsc, oneshot, watch};
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;

use super::drops::Drops;
use super::positions::Positions;
use super::send::{Outcome, Sender};

/// A batch goes at most this long after its first row.
const SHIP_EVERY: Duration = Duration::from_secs(2);
/// Of NDJSON before gzip, per batch.
const MAX_BATCH_BYTES: usize = 1 << 20;
const MAX_BATCH_ROWS: usize = 10_000;
/// Metrics rows (both tables together) kept while Meridian is unreachable.
const MAX_METRICS_BUFFER: usize = 16 << 20;
/// Log and HTTP sources wait while this much is pending.
const MAX_EVENTS_PENDING: usize = 4 << 20;
/// Rows a log or HTTP source may hand over before it waits its turn.
const EVENTS_WAITING: usize = 64;

/// One encoded row waiting to ship.
#[derive(Debug)]
pub struct Queued {
    /// The row's JSON and a newline.
    pub line: Vec<u8>,
    /// The followed container whose saved position the row moves once its
    /// batch is taken, and to where.
    pub position: Option<(String, OffsetDateTime)>,
}

enum Control {
    Resume,
    Pause,
    Dropped(Table, u64),
    Health(oneshot::Sender<BTreeMap<Table, SourceHealth>>),
}

/// What a batch in flight reports.
pub enum Event {
    /// It is being retried: its sources wait.
    Retrying {
        table: Table,
        epoch: u64,
        error: String,
    },
    Done {
        table: Table,
        epoch: u64,
        outcome: Outcome,
    },
}

/// The handle sources ship through. Cheap to clone.
#[derive(Clone)]
pub struct Shipper {
    metrics: mpsc::UnboundedSender<(Table, Queued)>,
    logs: mpsc::Sender<Queued>,
    http: mpsc::Sender<Queued>,
    control: mpsc::UnboundedSender<Control>,
}

impl std::fmt::Debug for Shipper {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("Shipper").finish_non_exhaustive()
    }
}

impl Shipper {
    /// Queues a metrics row. It never waits.
    pub fn add_metric<R: Row>(&self, row: &R) {
        match encode(row, None) {
            Some(queued) => {
                let _ = self.metrics.send((R::TABLE, queued));
            }
            None => self.dropped(R::TABLE, 1),
        }
    }

    /// Queues a log or HTTP row that moves `position` once taken; waits
    /// while its table is held.
    pub async fn add_event<R: Row>(&self, row: &R, position: (String, OffsetDateTime)) {
        let Some(queued) = encode(row, Some(position)) else {
            self.dropped(R::TABLE, 1);
            return;
        };
        let queue = match R::TABLE {
            Table::Http => &self.http,
            _ => &self.logs,
        };
        let _ = queue.send(queued).await;
    }

    /// Counts rows a source couldn't ship, for the health's drops.
    pub fn dropped(&self, table: Table, rows: u64) {
        let _ = self.control.send(Control::Dropped(table, rows));
    }

    pub fn resume(&self) {
        let _ = self.control.send(Control::Resume);
    }

    pub fn pause(&self) {
        let _ = self.control.send(Control::Pause);
    }

    /// Each table's last batch taken, drops in the last hour and last error.
    pub async fn health(&self) -> BTreeMap<Table, SourceHealth> {
        let (tx, rx) = oneshot::channel();
        if self.control.send(Control::Health(tx)).is_err() {
            return BTreeMap::new();
        }
        rx.await.unwrap_or_default()
    }
}

fn encode<R: Row>(row: &R, position: Option<(String, OffsetDateTime)>) -> Option<Queued> {
    let mut line = serde_json::to_vec(row).ok()?;
    line.push(b'\n');
    Some(Queued { line, position })
}

/// One table's pending rows and health.
#[derive(Debug, Default)]
struct Queue {
    rows: VecDeque<Queued>,
    bytes: usize,
    /// When the oldest pending row arrived.
    first: Option<Instant>,
    in_flight: bool,
    /// The batch in flight is being retried.
    retrying: bool,
    last_batch_at: Option<OffsetDateTime>,
    last_error: String,
    drops: Drops,
}

impl Queue {
    fn push(&mut self, row: Queued) {
        if self.rows.is_empty() {
            self.first = Some(Instant::now());
        }
        self.bytes += row.line.len();
        self.rows.push_back(row);
    }

    fn due(&self) -> Option<Instant> {
        if self.in_flight || self.rows.is_empty() {
            return None;
        }
        if self.rows.len() >= MAX_BATCH_ROWS || self.bytes >= MAX_BATCH_BYTES {
            return Some(Instant::now());
        }
        self.first.map(|first| first + SHIP_EVERY)
    }

    /// The oldest rows that fit one batch.
    fn cut(&mut self) -> Vec<Queued> {
        let (mut size, mut n) = (0, 0);
        for row in &self.rows {
            if n == MAX_BATCH_ROWS || (n > 0 && size + row.line.len() > MAX_BATCH_BYTES) {
                break;
            }
            size += row.line.len();
            n += 1;
        }
        self.bytes -= size;
        let batch: Vec<Queued> = self.rows.drain(..n).collect();
        self.first = (!self.rows.is_empty()).then(Instant::now);
        batch
    }

    fn clear(&mut self) {
        self.rows.clear();
        self.bytes = 0;
        self.first = None;
        self.retrying = false;
    }
}

/// The task that owns the queues.
pub struct ShipperTask {
    metrics: mpsc::UnboundedReceiver<(Table, Queued)>,
    logs: mpsc::Receiver<Queued>,
    http: mpsc::Receiver<Queued>,
    control: mpsc::UnboundedReceiver<Control>,
    events_tx: mpsc::UnboundedSender<Event>,
    events: mpsc::UnboundedReceiver<Event>,
    sender: Arc<Sender>,
    positions: Positions,
    /// Where a 409 says Meridian's history is off.
    wish: watch::Sender<bool>,
    queues: BTreeMap<Table, Queue>,
    active: bool,
    /// Each pause starts a new epoch and stops the old one's batches.
    epoch: u64,
    shutdown: CancellationToken,
    /// Cancelled by a pause or the shutdown: the epoch's batches stop.
    abort: CancellationToken,
}

/// The shipper's handle and the task to run.
pub fn shipper(
    sender: Sender,
    positions: Positions,
    wish: watch::Sender<bool>,
    shutdown: CancellationToken,
) -> (Shipper, ShipperTask) {
    let (metrics_tx, metrics) = mpsc::unbounded_channel();
    let (logs_tx, logs) = mpsc::channel(EVENTS_WAITING);
    let (http_tx, http) = mpsc::channel(EVENTS_WAITING);
    let (control_tx, control) = mpsc::unbounded_channel();
    let (events_tx, events) = mpsc::unbounded_channel();
    let handle = Shipper {
        metrics: metrics_tx,
        logs: logs_tx,
        http: http_tx,
        control: control_tx,
    };
    let task = ShipperTask {
        metrics,
        logs,
        http,
        control,
        events_tx,
        events,
        sender: Arc::new(sender),
        positions,
        wish,
        queues: Table::ALL
            .into_iter()
            .map(|table| (table, Queue::default()))
            .collect(),
        active: false,
        epoch: 0,
        abort: shutdown.child_token(),
        shutdown,
    };
    (handle, task)
}

impl ShipperTask {
    /// Ships until `shutdown`, then waits for the batches in flight to stop.
    pub async fn run(mut self) {
        let shutdown = self.shutdown.clone();
        let batches = TaskTracker::new();
        loop {
            let due = self.queues.values().filter_map(Queue::due).min();
            let takes_logs = self.takes(Table::Logs);
            let takes_http = self.takes(Table::Http);
            tokio::select! {
                () = shutdown.cancelled() => break,
                Some(control) = self.control.recv() => self.control(control),
                Some(event) = self.events.recv() => self.event(event),
                Some((table, row)) = self.metrics.recv() => self.add_metric(table, row),
                Some(row) = self.logs.recv(), if takes_logs => self.add(Table::Logs, row),
                Some(row) = self.http.recv(), if takes_http => self.add(Table::Http, row),
                () = sleep_until(due), if due.is_some() => {}
            }
            self.dispatch(&batches);
        }
        batches.close();
        batches.wait().await;
    }

    /// Whether a log or HTTP source may hand over a row now. While paused,
    /// rows are taken only to be thrown away.
    fn takes(&self, table: Table) -> bool {
        !self.active
            || self
                .queues
                .get(&table)
                .is_some_and(|queue| !queue.retrying && queue.bytes < MAX_EVENTS_PENDING)
    }

    fn control(&mut self, control: Control) {
        match control {
            Control::Resume => {
                self.active = true;
                for queue in self.queues.values_mut() {
                    // What went wrong before the stop is history.
                    queue.last_error.clear();
                }
            }
            Control::Pause => {
                self.active = false;
                for queue in self.queues.values_mut() {
                    queue.clear();
                }
                self.abort.cancel();
                self.abort = self.shutdown.child_token();
                self.epoch += 1;
            }
            Control::Dropped(table, rows) => {
                if let Some(queue) = self.queues.get_mut(&table) {
                    queue.drops.count(rows);
                }
            }
            Control::Health(reply) => {
                let health = self
                    .queues
                    .iter()
                    .map(|(table, queue)| {
                        let health = SourceHealth {
                            last_batch_at: queue.last_batch_at,
                            rows_dropped_1h: queue.drops.last_hour(),
                            last_error: queue.last_error.clone(),
                        };
                        (*table, health)
                    })
                    .collect();
                let _ = reply.send(health);
            }
        }
    }

    fn event(&mut self, event: Event) {
        match event {
            Event::Retrying {
                table,
                epoch,
                error,
            } => {
                let current = self.active && epoch == self.epoch;
                if let Some(queue) = self.queues.get_mut(&table)
                    && current
                {
                    queue.last_error = error;
                    queue.retrying = true;
                }
            }
            Event::Done {
                table,
                epoch,
                outcome,
            } => {
                let current = epoch == self.epoch;
                let Some(queue) = self.queues.get_mut(&table) else {
                    return;
                };
                queue.in_flight = false;
                if current {
                    queue.retrying = false;
                }
                match outcome {
                    Outcome::Taken { skipped } => {
                        queue.drops.count(skipped);
                        queue.last_batch_at = Some(OffsetDateTime::now_utc());
                        queue.last_error.clear();
                    }
                    Outcome::Refused { error, rows } => {
                        queue.last_error = error;
                        queue.drops.count(rows);
                    }
                    Outcome::HistoryOff => {
                        "Meridian's history is off".clone_into(&mut queue.last_error);
                        tracing::info!(
                            table = %table,
                            "telemetry: Meridian's history is off; collection stops until Meridian asks for it again"
                        );
                        self.wish.send_replace(false);
                    }
                    Outcome::Aborted => {}
                }
            }
        }
    }

    fn add_metric(&mut self, table: Table, row: Queued) {
        if !self.active {
            return;
        }
        let Some(queue) = self.queues.get_mut(&table) else {
            return;
        };
        queue.push(row);
        self.trim_metrics(table);
    }

    fn add(&mut self, table: Table, row: Queued) {
        // Rows that arrive while paused are dropped without a count:
        // Meridian asked for none.
        if !self.active {
            return;
        }
        if let Some(queue) = self.queues.get_mut(&table) {
            queue.push(row);
        }
    }

    /// Keeps both metrics tables within [`MAX_METRICS_BUFFER`] together: the
    /// oldest rows of `added`, the table just added to, go first, then the
    /// other's, never `added`'s newest row. Drops count against the table
    /// that lost them.
    fn trim_metrics(&mut self, added: Table) {
        let other = match added {
            Table::HostMetrics => Table::ContainerMetrics,
            _ => Table::HostMetrics,
        };
        let mut total: usize = [added, other]
            .iter()
            .filter_map(|table| self.queues.get(table))
            .map(|queue| queue.bytes)
            .sum();
        for (table, keep) in [(added, 1), (other, 0)] {
            let Some(queue) = self.queues.get_mut(&table) else {
                continue;
            };
            let mut dropped = 0u64;
            while total > MAX_METRICS_BUFFER && queue.rows.len() > keep {
                let Some(row) = queue.rows.pop_front() else {
                    break;
                };
                total -= row.line.len();
                queue.bytes -= row.line.len();
                dropped += 1;
            }
            if queue.rows.is_empty() {
                queue.first = None;
            }
            queue.drops.count(dropped);
        }
    }

    /// Sends every table's batch that is due and has none in flight.
    fn dispatch(&mut self, batches: &TaskTracker) {
        let now = Instant::now();
        for (table, queue) in &mut self.queues {
            if queue.due().is_none_or(|due| due > now) {
                continue;
            }
            let batch = queue.cut();
            queue.in_flight = true;
            let sender = Arc::clone(&self.sender);
            let positions = self.positions.clone();
            let events = self.events_tx.clone();
            let (table, epoch, abort) = (*table, self.epoch, self.abort.clone());
            batches.spawn(async move {
                let outcome = sender
                    .send(table, batch, &positions, &events, epoch, &abort)
                    .await;
                let _ = events.send(Event::Done {
                    table,
                    epoch,
                    outcome,
                });
            });
        }
    }
}

async fn sleep_until(at: Option<Instant>) {
    match at {
        Some(at) => tokio::time::sleep_until(at).await,
        None => std::future::pending().await,
    }
}
