//! Builds' log lines on their way to ClickHouse. [`BuildLogs::append`] never
//! blocks the build it is called from: it hands the chunk to the shipper
//! through a bounded channel, and the shipper splits lines, batches them,
//! and inserts every two seconds.

use std::collections::{HashMap, VecDeque};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;
use uuid::Uuid;

use bytes::Bytes;
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio::sync::mpsc;
use tokio_util::sync::CancellationToken;

use super::resolve::Resolver;
use super::rows::BuildLogRow;
use crate::clickhouse::{Client, TABLE_BUILD_LOGS};
use crate::store::Store;

/// How often lines are shipped, and how long a line without its newline
/// waits for the rest.
const FLUSH_EVERY: Duration = Duration::from_secs(2);
/// The most lines waiting, queued or in failed batches; past it the oldest
/// batches are dropped.
const MAX_LINES: usize = 20_000;
/// The most lines in one insert.
const BATCH_LINES: usize = 5_000;
/// The longest line kept whole, in bytes. A build that redraws a progress
/// bar with `\r` and no newline would otherwise grow one line without end;
/// past this it is cut into lines of this length.
const MAX_LINE_BYTES: usize = 64 << 10;
/// The most chunks waiting for the shipper.
const CHUNKS: usize = 4_096;
/// How long the last flush at shutdown may take.
const LAST_FLUSH: Duration = Duration::from_secs(5);

/// A chunk of a deployment's build log, as appended.
#[derive(Debug)]
struct Chunk {
    deployment: Uuid,
    at: OffsetDateTime,
    bytes: Vec<u8>,
}

/// A line of a build log, stamped when it arrived.
#[derive(Clone, Debug)]
struct Line {
    deployment: Uuid,
    at: OffsetDateTime,
    text: Vec<u8>,
}

/// Builds' log lines on their way to ClickHouse. Cloning it is cheap.
#[derive(Clone, Debug)]
pub struct BuildLogs {
    inner: Arc<Inner>,
}

#[derive(Debug)]
struct Inner {
    clickhouse: Client,
    chunks: mpsc::Sender<Chunk>,
    /// The shipper's end, taken once by [`BuildLogs::run`].
    receiver: Mutex<Option<mpsc::Receiver<Chunk>>>,
    /// Lines dropped because the shipper was behind, since it last said so.
    dropped: AtomicU64,
}

impl BuildLogs {
    pub fn new(clickhouse: Client) -> Self {
        let (chunks, receiver) = mpsc::channel(CHUNKS);
        Self {
            inner: Arc::new(Inner {
                clickhouse,
                chunks,
                receiver: Mutex::new(Some(receiver)),
                dropped: AtomicU64::new(0),
            }),
        }
    }

    /// Queues a chunk of a deployment's build log, split into lines; a
    /// partial last line waits for the rest. It never blocks: lines are
    /// dropped, and counted, when the shipper is behind.
    pub fn append(&self, deployment_id: Uuid, chunk: &[u8]) {
        if chunk.is_empty() {
            return;
        }
        let chunk = Chunk {
            deployment: deployment_id,
            at: OffsetDateTime::now_utc(),
            bytes: chunk.to_vec(),
        };
        if let Err(err) = self.inner.chunks.try_send(chunk) {
            let (mpsc::error::TrySendError::Full(c) | mpsc::error::TrySendError::Closed(c)) = &err;
            #[allow(
                clippy::naive_bytecount,
                reason = "chunks are small and only counted when dropped"
            )]
            let lines = c.bytes.iter().filter(|b| **b == b'\n').count().max(1);
            self.inner
                .dropped
                .fetch_add(u64::try_from(lines).unwrap_or(u64::MAX), Ordering::Relaxed);
        }
    }

    /// Ships queued lines until `cancel`, then flushes what is left.
    pub async fn run(&self, store: Store, cancel: CancellationToken) {
        let receiver = self
            .inner
            .receiver
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .take();
        let Some(mut receiver) = receiver else {
            return;
        };
        let mut shipper = Shipper {
            clickhouse: self.inner.clickhouse.clone(),
            store,
            resolver: Resolver::default(),
            partial: HashMap::new(),
            queue: Vec::new(),
            pending: VecDeque::new(),
            dropped: 0,
            down: false,
        };
        let mut tick = tokio::time::interval(FLUSH_EVERY);
        tick.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Delay);
        loop {
            tokio::select! {
                () = cancel.cancelled() => break,
                chunk = receiver.recv() => match chunk {
                    Some(chunk) => shipper.split(chunk),
                    None => break,
                },
                _ = tick.tick() => {
                    self.say_dropped();
                    if cancel.run_until_cancelled(shipper.flush(false)).await.is_none() {
                        break;
                    }
                }
            }
        }
        receiver.close();
        while let Ok(chunk) = receiver.try_recv() {
            shipper.split(chunk);
        }
        if tokio::time::timeout(LAST_FLUSH, shipper.flush(true))
            .await
            .is_err()
        {
            tracing::warn!("build logs: the last lines weren't shipped in time");
        }
        self.say_dropped();
    }

    fn say_dropped(&self) {
        let dropped = self.inner.dropped.swap(0, Ordering::Relaxed);
        if dropped > 0 {
            tracing::warn!(
                lines = dropped,
                "build logs: dropped lines; the shipper was behind"
            );
        }
    }
}

/// Lines on their way to ClickHouse, with the dedup token they keep across
/// retries and, once made, the exact rows they send.
struct Batch {
    token: String,
    lines: Vec<Line>,
    body: Option<Bytes>,
}

/// The shipper's state, owned by its task.
struct Shipper {
    clickhouse: Client,
    store: Store,
    resolver: Resolver,
    /// Each deployment's last line, until its newline comes.
    partial: HashMap<Uuid, Line>,
    queue: Vec<Line>,
    pending: VecDeque<Batch>,
    /// Lines dropped for want of room since the shipper last said so.
    dropped: u64,
    /// Whether the last insert failed or ClickHouse wasn't ready: a failure
    /// is said once when it starts, and the lines dropped meanwhile when
    /// shipping works again.
    down: bool,
}

impl Shipper {
    /// Splits a chunk into lines after the deployment's partial line.
    fn split(&mut self, chunk: Chunk) {
        let (mut text, mut at) = match self.partial.remove(&chunk.deployment) {
            Some(partial) => {
                let mut text = partial.text;
                text.extend_from_slice(&chunk.bytes);
                (text, partial.at)
            }
            None => (chunk.bytes, chunk.at),
        };
        while !text.is_empty() {
            let newline = text
                .iter()
                .take(MAX_LINE_BYTES + 1)
                .position(|b| *b == b'\n');
            let (end, next) = match newline {
                Some(end) => (end, end + 1),
                None if text.len() > MAX_LINE_BYTES => {
                    let cut = char_start(&text, MAX_LINE_BYTES);
                    (cut, cut)
                }
                None => {
                    self.partial.insert(
                        chunk.deployment,
                        Line {
                            deployment: chunk.deployment,
                            at,
                            text,
                        },
                    );
                    return;
                }
            };
            let rest = text.split_off(next);
            text.truncate(end);
            self.push(Line {
                deployment: chunk.deployment,
                at,
                text,
            });
            text = rest;
            at = chunk.at;
        }
    }

    /// Queues a line that has something in it, while there is room.
    fn push(&mut self, mut line: Line) {
        while line.text.last() == Some(&b'\r') {
            line.text.pop();
        }
        if line.text.iter().all(u8::is_ascii_whitespace) {
            return;
        }
        if self.queue.len() >= MAX_LINES {
            self.dropped += 1;
            return;
        }
        self.queue.push(line);
    }

    /// Inserts what is queued. A line left without its newline is sent once
    /// it has waited a flush (or at shutdown, `all`). Queued lines are cut
    /// into batches once; a batch that fails is retried whole, under its own
    /// token, at the next flush.
    async fn flush(&mut self, all: bool) {
        let now = OffsetDateTime::now_utc();
        let waited: Vec<Uuid> = self
            .partial
            .iter()
            .filter(|(_, line)| all || now - line.at >= FLUSH_EVERY)
            .map(|(id, _)| *id)
            .collect();
        for id in waited {
            if let Some(line) = self.partial.remove(&id) {
                self.push(line);
            }
        }
        let mut lines = std::mem::take(&mut self.queue);
        while !lines.is_empty() {
            let rest = lines.split_off(lines.len().min(BATCH_LINES));
            let mut id = [0u8; 16];
            rand::fill(&mut id);
            self.pending.push_back(Batch {
                token: format!("build:{}", hex::encode(id)),
                lines,
                body: None,
            });
            lines = rest;
        }
        let mut total: usize = self.pending.iter().map(|b| b.lines.len()).sum();
        while total > MAX_LINES && self.pending.len() > 1 {
            if let Some(dropped) = self.pending.pop_front() {
                total -= dropped.lines.len();
                self.dropped += u64::try_from(dropped.lines.len()).unwrap_or(u64::MAX);
            }
        }
        // While ClickHouse isn't ready an insert can only fail; the lines
        // wait for it, and the keeper already says why it isn't.
        if !self.clickhouse.ready() {
            self.down = true;
            return;
        }
        while let Some(batch) = self.pending.front_mut() {
            if !Self::insert(
                &self.clickhouse,
                &self.store,
                &self.resolver,
                batch,
                !self.down,
            )
            .await
            {
                self.down = true;
                return;
            }
            self.pending.pop_front();
        }
        self.down = false;
        if self.dropped > 0 {
            tracing::warn!(
                lines = self.dropped,
                "build logs: dropped lines while ClickHouse was behind or away"
            );
            self.dropped = 0;
        }
    }

    /// Sends a batch. True when it is done with: stored, or refused for
    /// good. A failure is logged when `say` is set: the first of a run.
    async fn insert(
        clickhouse: &Client,
        store: &Store,
        resolver: &Resolver,
        batch: &mut Batch,
        say: bool,
    ) -> bool {
        let body = if let Some(body) = &batch.body {
            body.clone()
        } else {
            let mut out = Vec::new();
            for line in &batch.lines {
                let (project, service) = match resolver.deployment(store, line.deployment).await {
                    Ok(ids) => ids,
                    Err(err) => {
                        if say {
                            tracing::warn!(
                                error = report(&err),
                                "build logs: resolve a deployment"
                            );
                        }
                        return false;
                    }
                };
                let text = String::from_utf8_lossy(&line.text);
                let row = BuildLogRow::new(line.at, project, service, line.deployment, &text);
                // A struct of numbers and strings always serializes.
                if serde_json::to_writer(&mut out, &row).is_ok() {
                    out.push(b'\n');
                }
            }
            let body = Bytes::from(out);
            batch.body = Some(body.clone());
            body
        };
        match clickhouse
            .insert(TABLE_BUILD_LOGS, &batch.token, body)
            .await
        {
            Ok(()) => true,
            Err(err) if err.is_refused() => {
                tracing::warn!(
                    error = report(&err),
                    "build logs: ClickHouse refused a batch; dropped"
                );
                true
            }
            Err(err) => {
                if say {
                    tracing::warn!(error = report(&err), "build logs: insert");
                }
                false
            }
        }
    }
}

/// Where the UTF-8 character holding byte `at` of `text` starts, so a cut
/// there splits no character; `at` itself when that would be the start.
fn char_start(text: &[u8], at: usize) -> usize {
    let mut cut = at;
    while cut > 0 && text.get(cut).is_some_and(|b| b & 0xC0 == 0x80) {
        cut -= 1;
    }
    if cut == 0 { at } else { cut }
}
