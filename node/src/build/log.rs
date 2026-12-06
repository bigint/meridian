//! A build's log on its way to Meridian. Whatever the build prints goes into
//! a [`BuildLog`], which never blocks; a shipper task owns the text not yet
//! sent and posts it every second, empty or not, because each post is also
//! how a build learns it was cancelled.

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

/// How often the log is sent, and the build checked for cancellation.
const SEND_EVERY: Duration = Duration::from_secs(1);
/// How often the last of the log is tried once the build is over, and the
/// longest wait between tries: its last lines say why a build failed.
const LAST_ATTEMPTS: u32 = 5;
const LAST_BACKOFF_CEILING: Duration = Duration::from_secs(8);

/// Where a build's output goes. Cheap to clone; the log is sent for the
/// last time once every clone is dropped.
#[derive(Debug, Clone)]
pub(super) struct BuildLog {
    text: mpsc::UnboundedSender<Bytes>,
}

impl BuildLog {
    /// Appends `line` and a newline.
    pub(super) fn line(&self, line: impl Display) {
        self.write(Bytes::from(format!("{line}\n")));
    }

    /// Appends `text` as it is.
    pub(super) fn write(&self, text: Bytes) {
        // The shipper is gone only once the build was cancelled, when
        // nobody reads the log any more.
        let _ = self.text.send(text);
    }
}

/// Starts shipping build `id`'s log. A 409 or 404 from Meridian cancels
/// `build`.
/// The task ends once every [`BuildLog`] is dropped and the rest is sent.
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
    /// The text not yet sent: at most [`MAX_BUILD_LOG_BYTES`], the end of
    /// it, as that is all Meridian keeps.
    pending: Vec<u8>,
    /// The last post failed; said once in meridian-builder's own log.
    failing: bool,
}

/// How a round of posts went.
enum Sent {
    All,
    Cancelled,
    /// The first `sent` bytes reached Meridian; the rest waits for the next
    /// round.
    Failed {
        sent: usize,
        err: ApiError,
    },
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
        // The build is over: send what is left, trying again a while if
        // Meridian can't take it, unless meridian-builder is stopping.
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

    /// Sends the pending text, still taking in what the build prints
    /// meanwhile. Until the `last` flush, a character the build has printed
    /// only part of waits for the rest, so Meridian never gets half of one.
    /// Returns whether Meridian cancelled the build.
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

/// Posts `text` in posts of at most [`MAX_LOG_POST`] bytes, or one empty
/// post when there is none.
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

/// How much of `text` ends on a character boundary: all of it, unless it
/// ends partway through a UTF-8 character. Bytes that aren't UTF-8 at all
/// count as whole; they are sent as they are.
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
