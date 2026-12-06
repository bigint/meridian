//! One container's lines grouped into the batches of the wire format.
//!
//! A batch holds at most [`MAX_LINES`] lines and [`MAX_BYTES`] of message,
//! and goes out at most [`BATCH_EVERY`] after its first line; no more than
//! [`BUDGET_BYTES`] of message (plus [`LINE_OVERHEAD`] a line) a second is
//! taken, and what the budget refuses is counted in the next batch's
//! `dropped`. History (the backlog) and live lines never share a batch.
//! Batches go out at most once per [`BATCH_EVERY`], which keeps a container
//! inside its share of Meridian's per-agent frame cap: a caller that finds
//! the batch held either waits before adding more (history, which is
//! bounded) or drops the line with [`Batcher::skip`] (live lines, which
//! aren't).
//!
//! A batcher never waits and never sends: each method hands back the batch
//! it finished, and the caller sends it.

use std::time::Duration;

use meridian_proto::agent::line::{ELLIPSIS, LogBatch, LogLine, MAX_MESSAGE_BYTES};
use tokio::time::Instant;

use crate::agent::docker::Line;

/// A batch goes out at most this long after its first line.
pub const BATCH_EVERY: Duration = Duration::from_millis(250);
const MAX_LINES: usize = 500;
const MAX_BYTES: usize = 256 << 10;
/// Of message, plus [`LINE_OVERHEAD`] a line, per second for one container.
const BUDGET_BYTES: usize = 512 << 10;
const BUDGET_WINDOW: Duration = Duration::from_secs(1);
/// What a line costs beyond its message on the wire (keys, stamp, stream),
/// so short and empty lines aren't free.
pub const LINE_OVERHEAD: usize = 64;

#[derive(Debug)]
pub struct Batcher {
    container: String,
    /// The batch being built is history.
    backlog: bool,
    lines: Vec<LogLine>,
    /// Bytes of message in `lines`.
    size: usize,
    /// Lines refused since the last batch.
    dropped: u64,
    /// When the batch got its first line or drop.
    opened: Option<Instant>,
    /// When the last batch went out.
    sent: Option<Instant>,
    /// The start of the budget's current second, and what it has taken.
    window: Option<Instant>,
    used: usize,
}

impl Batcher {
    pub fn new(container: &str) -> Self {
        Self {
            container: container.to_owned(),
            backlog: false,
            lines: Vec::new(),
            size: 0,
            dropped: 0,
            opened: None,
            sent: None,
            window: None,
            used: 0,
        }
    }

    /// Takes one line, `history` saying whether it is from the backlog.
    pub fn add(&mut self, line: Line, history: bool) -> Option<LogBatch> {
        let now = Instant::now();
        let mut done = None;
        if !self.lines.is_empty() && self.backlog != history {
            done = self.flush(false);
        }
        if self.lines.is_empty() {
            self.backlog = history;
        }
        if self
            .window
            .is_none_or(|window| now.duration_since(window) >= BUDGET_WINDOW)
        {
            self.window = Some(now);
            self.used = 0;
        }
        let cost = line.message.len() + LINE_OVERHEAD;
        if self.used + cost > BUDGET_BYTES {
            self.dropped += 1;
            self.opened.get_or_insert(now);
            return done;
        }
        if self.lines.len() >= MAX_LINES || self.size + line.message.len() > MAX_BYTES {
            done = self.flush(false);
        }
        self.opened.get_or_insert(now);
        self.used += cost;
        self.size += line.message.len();
        self.lines.push(line.into_wire());
        done
    }

    /// The batch, once it is [`BATCH_EVERY`] old, or full with the last
    /// batch [`BATCH_EVERY`] ago.
    pub fn flush_due(&mut self) -> Option<LogBatch> {
        if self.lines.is_empty() && self.dropped == 0 {
            return None;
        }
        let now = Instant::now();
        let old = self
            .opened
            .is_some_and(|opened| now.duration_since(opened) >= BATCH_EVERY);
        if old || (self.full() && self.since_sent(now) >= BATCH_EVERY) {
            return self.flush(false);
        }
        None
    }

    /// The next line might not fit.
    fn full(&self) -> bool {
        self.lines.len() >= MAX_LINES || self.size + MAX_MESSAGE_BYTES + ELLIPSIS.len() > MAX_BYTES
    }

    /// The batch is full and may not go out yet: the caller waits (for
    /// [`Batcher::wait`] at most) before adding another line.
    pub fn held(&self) -> bool {
        self.full() && self.since_sent(Instant::now()) < BATCH_EVERY
    }

    pub fn wait(&self) -> Duration {
        BATCH_EVERY.saturating_sub(self.since_sent(Instant::now()))
    }

    fn since_sent(&self, now: Instant) -> Duration {
        self.sent
            .map_or(Duration::MAX, |sent| now.duration_since(sent))
    }

    /// Counts a line the caller dropped because the batch was held.
    pub fn skip(&mut self) {
        self.dropped += 1;
        self.opened.get_or_insert(Instant::now());
    }

    /// What is left, with `ended` set: Docker closed the stream.
    pub fn finish(&mut self) -> Option<LogBatch> {
        self.flush(true)
    }

    /// The batch. An empty one goes only if it carries drops or the end.
    pub fn flush(&mut self, ended: bool) -> Option<LogBatch> {
        if !ended && self.lines.is_empty() && self.dropped == 0 {
            return None;
        }
        let batch = LogBatch {
            container: self.container.clone(),
            backlog: self.backlog,
            lines: std::mem::take(&mut self.lines),
            dropped: std::mem::take(&mut self.dropped),
            ended,
        };
        self.size = 0;
        self.opened = None;
        self.sent = Some(Instant::now());
        Some(batch)
    }
}
