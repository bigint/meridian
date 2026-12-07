use std::fmt::Display;
use std::time::Duration;
use uuid::Uuid;

use bytes::Bytes;
use meridian_proto::build::{MAX_BUILD_LOG_BYTES, MAX_LOG_POST};
use meridian_proto::runtime::report;
use tokio::sync::mpsc;
use tokio::task::JoinHandle;
use tokio::time::{Instant, MissedTickBehavior};
use tokio_util::sync::CancellationToken;

use super::api::{Api, ApiError, Appended};
use crate::backoff::{doubled, jittered, unit};

/// Each post, empty or not, is also how a build learns it was cancelled.
const SEND_EVERY: Duration = Duration::from_secs(1);
/// The last lines say why a build failed, so they get retries.
const LAST_ATTEMPTS: u32 = 5;
const LAST_BACKOFF_CEILING: Duration = Duration::from_secs(8);

/// The log is sent for the last time once every clone is dropped.
#[derive(Debug, Clone)]
pub(super) struct BuildLog {
    text: mpsc::UnboundedSender<Bytes>,
}

impl BuildLog {
    pub(super) fn line(&self, line: impl Display) {
        self.write(Bytes::from(format!("{line}\n")));
    }

    pub(super) fn write(&self, text: Bytes) {
        // The shipper is gone only after a cancel, when nobody reads the log.
        let _ = self.text.send(text);
    }
}

pub(super) fn start(api: Api, id: Uuid, build: CancellationToken) -> (BuildLog, JoinHandle<()>) {
    let (text, incoming) = mpsc::unbounded_channel();
    let shipper = Shipper {
        api,
        id,
        build,
        pending: Vec::new(),
        failing: false,
    };
    (BuildLog { text }, tokio::spawn(shipper.run(incoming)))
}

struct Shipper {
    api: Api,
    id: Uuid,
    build: CancellationToken,
    /// Only the end, as that is all Meridian keeps.
    pending: Vec<u8>,
    failing: bool,
}

enum Sent {
    All,
    Cancelled,
    Failed { sent: usize, err: ApiError },
}

impl Shipper {
    async fn run(mut self, mut incoming: mpsc::UnboundedReceiver<Bytes>) {
        let mut ticks = tokio::time::interval_at(Instant::now() + SEND_EVERY, SEND_EVERY);
        ticks.set_missed_tick_behavior(MissedTickBehavior::Delay);
        loop {
            tokio::select! {
                text = incoming.recv() => match text {
                    Some(text) => self.keep(&text),
                    None => break,
                },
                _ = ticks.tick() => {
                    if self.flush(&mut incoming, false).await {
                        return;
                    }
                }
            }
        }
        for attempt in 1..=LAST_ATTEMPTS {
            if self.flush(&mut incoming, true).await || !self.failing {
                return;
            }
            if attempt == LAST_ATTEMPTS || self.build.is_cancelled() {
                break;
            }
            let wait = doubled(SEND_EVERY, LAST_BACKOFF_CEILING, attempt - 1);
            tokio::select! {
                () = tokio::time::sleep(jittered(wait, unit())) => {}
                () = self.build.cancelled() => break,
            }
        }
        tracing::warn!(
            "build {}: log: gave up on its last {} bytes",
            self.id,
            self.pending.len()
        );
    }

    fn keep(&mut self, text: &[u8]) {
        self.pending.extend_from_slice(text);
        if let Some(over) = self.pending.len().checked_sub(MAX_BUILD_LOG_BYTES) {
            self.pending.drain(..over);
        }
    }

    /// Until the `last` flush, a partly printed character waits for the rest, so Meridian never gets half of one.
    async fn flush(&mut self, incoming: &mut mpsc::UnboundedReceiver<Bytes>, last: bool) -> bool {
        let mut pending = std::mem::take(&mut self.pending);
        if !last {
            let whole = complete(&pending);
            self.pending = pending.split_off(whole);
        }
        let pending = Bytes::from(pending);
        let mut arrived = Vec::new();
        let sent = {
            let posts = post_all(&self.api, self.id, pending.clone());
            tokio::pin!(posts);
            let mut open = true;
            loop {
                tokio::select! {
                    sent = &mut posts => break sent,
                    text = incoming.recv(), if open => match text {
                        Some(text) => {
                            // Posts can take a while; only the end is kept.
                            arrived.extend_from_slice(&text);
                            if let Some(over) = arrived.len().checked_sub(MAX_BUILD_LOG_BYTES) {
                                arrived.drain(..over);
                            }
                        }
                        None => open = false,
                    },
                }
            }
        };
        match sent {
            Sent::All => self.failing = false,
            Sent::Cancelled => {
                self.build.cancel();
                return true;
            }
            Sent::Failed { sent, err } => {
                if !self.failing {
                    tracing::warn!("build {}: log: {}", self.id, report(&err));
                }
                self.failing = true;
                // Ahead of the held-back partial character, which follows it.
                let held = std::mem::take(&mut self.pending);
                self.keep(&pending[sent..]);
                self.keep(&held);
            }
        }
        self.keep(&arrived);
        false
    }
}

async fn post_all(api: &Api, id: Uuid, text: Bytes) -> Sent {
    let mut sent = 0;
    loop {
        let mut end = (sent + MAX_LOG_POST).min(text.len());
        if end < text.len() {
            // Between characters, as long as that still sends something.
            let whole = sent + complete(&text[sent..end]);
            if whole > sent {
                end = whole;
            }
        }
        match api.append_log(id, text.slice(sent..end)).await {
            Ok(Appended::Yes) => {}
            Ok(Appended::Cancelled) => return Sent::Cancelled,
            Err(err) => return Sent::Failed { sent, err },
        }
        sent = end;
        if sent == text.len() {
            return Sent::All;
        }
    }
}

/// Up to the last whole UTF-8 character; bytes that aren't UTF-8 count as whole.
fn complete(text: &[u8]) -> usize {
    let len = text.len();
    for back in 1..=len.min(4) {
        let at = len - back;
        let byte = text[at];
        if byte & 0xC0 == 0x80 {
            continue; // A continuation byte: the character starts earlier.
        }
        let width = match byte {
            0xF0.. => 4,
            0xE0.. => 3,
            0xC0.. => 2,
            _ => 1,
        };
        return if back < width { at } else { len };
    }
    len
}
