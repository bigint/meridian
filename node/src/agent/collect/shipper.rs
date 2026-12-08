use std::collections::{BTreeMap, VecDeque};
use std::sync::Arc;
use std::time::Duration;

use meridian_proto::agent::telemetry::{Row, SourceHealth, Table};
use time::OffsetDateTime;
use tokio::sync::{mpsc, oneshot};
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;

use super::drops::Drops;
use super::positions::Positions;
use super::send::{Outcome, Sender};

/// Each batch is a new ClickHouse part, so fewer is cheaper.
const SHIP_EVERY: Duration = Duration::from_secs(10);
/// NDJSON before gzip.
const MAX_BATCH_BYTES: usize = 1 << 20;
const MAX_BATCH_ROWS: usize = 10_000;
const MAX_METRICS_BUFFER: usize = 16 << 20;
const MAX_EVENTS_PENDING: usize = 4 << 20;
const EVENTS_WAITING: usize = 64;

#[derive(Debug)]
pub struct Queued {
    pub line: Vec<u8>,
    pub position: Option<(String, OffsetDateTime)>,
}

enum Control {
    Dropped(Table, u64),
    Health(oneshot::Sender<BTreeMap<Table, SourceHealth>>),
}

pub enum Event {
    Retrying { table: Table, error: String },
    Done { table: Table, outcome: Outcome },
}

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
    pub fn add_metric<R: Row>(&self, row: &R) {
        match encode(row, None) {
            Some(queued) => {
                let _ = self.metrics.send((R::TABLE, queued));
            }
            None => self.dropped(R::TABLE, 1),
        }
    }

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

    pub fn dropped(&self, table: Table, rows: u64) {
        let _ = self.control.send(Control::Dropped(table, rows));
    }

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

#[derive(Debug, Default)]
struct Queue {
    rows: VecDeque<Queued>,
    bytes: usize,
    first: Option<Instant>,
    in_flight: bool,
    retrying: bool,
    last_batch_at: Option<OffsetDateTime>,
    last_error: Option<String>,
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
        // A full batch has been due since its first row: a fresh now would land after dispatch's and never ship.
        if self.rows.len() >= MAX_BATCH_ROWS || self.bytes >= MAX_BATCH_BYTES {
            return self.first;
        }
        self.first.map(|first| first + SHIP_EVERY)
    }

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
}

pub struct ShipperTask {
    metrics: mpsc::UnboundedReceiver<(Table, Queued)>,
    logs: mpsc::Receiver<Queued>,
    http: mpsc::Receiver<Queued>,
    control: mpsc::UnboundedReceiver<Control>,
    events_tx: mpsc::UnboundedSender<Event>,
    events: mpsc::UnboundedReceiver<Event>,
    sender: Arc<Sender>,
    positions: Positions,
    queues: BTreeMap<Table, Queue>,
    shutdown: CancellationToken,
}

pub fn shipper(
    sender: Sender,
    positions: Positions,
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
        queues: Table::ALL
            .into_iter()
            .map(|table| (table, Queue::default()))
            .collect(),
        shutdown,
    };
    (handle, task)
}

impl ShipperTask {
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

    fn takes(&self, table: Table) -> bool {
        self.queues
            .get(&table)
            .is_some_and(|queue| !queue.retrying && queue.bytes < MAX_EVENTS_PENDING)
    }

    fn control(&mut self, control: Control) {
        match control {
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
            Event::Retrying { table, error } => {
                if let Some(queue) = self.queues.get_mut(&table) {
                    queue.last_error = Some(error);
                    queue.retrying = true;
                }
            }
            Event::Done { table, outcome } => {
                let Some(queue) = self.queues.get_mut(&table) else {
                    return;
                };
                queue.in_flight = false;
                queue.retrying = false;
                match outcome {
                    Outcome::Taken { skipped } => {
                        queue.drops.count(skipped);
                        queue.last_batch_at = Some(OffsetDateTime::now_utc());
                        queue.last_error = None;
                    }
                    Outcome::Refused { error, rows } => {
                        queue.last_error = Some(error);
                        queue.drops.count(rows);
                    }
                    Outcome::Aborted => {}
                }
            }
        }
    }

    fn add_metric(&mut self, table: Table, row: Queued) {
        let Some(queue) = self.queues.get_mut(&table) else {
            return;
        };
        queue.push(row);
        self.trim_metrics(table);
    }

    fn add(&mut self, table: Table, row: Queued) {
        if let Some(queue) = self.queues.get_mut(&table) {
            queue.push(row);
        }
    }

    /// Drops `added`'s oldest rows first, then the other's, never `added`'s newest row.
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
            let (table, abort) = (*table, self.shutdown.clone());
            batches.spawn(async move {
                let outcome = sender.send(table, batch, &positions, &events, &abort).await;
                let _ = events.send(Event::Done { table, outcome });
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

#[cfg(test)]
mod tests {
    use super::*;

    /// A batch past the size cap ships at once, not only when its 10 s are up.
    #[tokio::test]
    async fn a_full_batch_dispatches() {
        let config = crate::agent::config::Config {
            labels: BTreeMap::new(),
            machine_id: "test".to_owned(),
            hostname: "test".to_owned(),
        };
        let server = crate::meridian::Config {
            url: "http://127.0.0.1:9".parse().unwrap(),
            token: String::new(),
        };
        let sender = Sender::new(&config, &server).unwrap();
        let positions = Positions::load().await;
        let (_handle, mut task) = shipper(sender, positions, CancellationToken::new());
        while task.queues[&Table::Http].bytes < MAX_BATCH_BYTES {
            task.add(
                Table::Http,
                Queued {
                    line: vec![b'x'; 1000],
                    position: None,
                },
            );
        }
        task.dispatch(&TaskTracker::new());
        assert!(task.queues[&Table::Http].in_flight);
    }
}
