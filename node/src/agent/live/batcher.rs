use std::time::Duration;

use meridian_proto::agent::line::{ELLIPSIS, LogBatch, LogLine, MAX_MESSAGE_BYTES};
use tokio::time::Instant;

use crate::agent::docker::Line;

pub const BATCH_EVERY: Duration = Duration::from_millis(250);
const MAX_LINES: usize = 500;
const MAX_BYTES: usize = 256 << 10;

#[derive(Debug)]
pub struct Batcher {
    container: String,
    backlog: bool,
    lines: Vec<LogLine>,
    size: usize,
    dropped: u64,
    opened: Option<Instant>,
    sent: Option<Instant>,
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
        }
    }

    pub fn add(&mut self, line: Line, history: bool) -> Option<LogBatch> {
        let now = Instant::now();
        let mut done = None;
        if !self.lines.is_empty() && self.backlog != history {
            done = self.flush(false);
        }
        if self.lines.is_empty() {
            self.backlog = history;
        }
        if self.lines.len() >= MAX_LINES || self.size + line.message.len() > MAX_BYTES {
            done = self.flush(false);
        }
        self.opened.get_or_insert(now);
        self.size += line.message.len();
        self.lines.push(line.into_wire());
        done
    }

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

    fn full(&self) -> bool {
        self.lines.len() >= MAX_LINES || self.size + MAX_MESSAGE_BYTES + ELLIPSIS.len() > MAX_BYTES
    }

    /// Full and may not go out yet: the caller waits before adding another line.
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

    pub fn skip(&mut self) {
        self.dropped += 1;
        self.opened.get_or_insert(Instant::now());
    }

    pub fn finish(&mut self) -> Option<LogBatch> {
        self.flush(true)
    }

    /// An empty batch goes only if it carries drops or the end.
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
