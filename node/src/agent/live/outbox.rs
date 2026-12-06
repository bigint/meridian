//! How frames reach the live line: while the line is ready they queue for
//! it, briefly; otherwise they are dropped. Frames are never kept for a
//! later session.

use std::time::Duration;

use meridian_proto::agent::line::AgentFrame;
use tokio::sync::{mpsc, watch};

/// How long a sender waits for room behind a slow write before the frame
/// is dropped, as a write on the wire may take this long before the line
/// gives up on it.
const SEND_TIMEOUT: Duration = Duration::from_secs(5);

/// The sending side of the line. Cheap to clone.
#[derive(Debug, Clone)]
pub struct Outbox {
    ready: watch::Receiver<bool>,
    frames: mpsc::Sender<String>,
}

impl Outbox {
    pub fn new(ready: watch::Receiver<bool>, frames: mpsc::Sender<String>) -> Self {
        Self { ready, frames }
    }

    /// Puts `frame` on the line; false when it was dropped because the line
    /// isn't ready.
    pub async fn send(&self, frame: &AgentFrame) -> bool {
        if !*self.ready.borrow() {
            return false;
        }
        let text = match serde_json::to_string(frame) {
            Ok(text) => text,
            Err(err) => {
                tracing::error!(error = %err, "live line: cannot encode a frame");
                return false;
            }
        };
        tokio::time::timeout(SEND_TIMEOUT, self.frames.send(text))
            .await
            .is_ok_and(|sent| sent.is_ok())
    }
}
