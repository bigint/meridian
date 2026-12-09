use std::time::Duration;

use meridian_proto::agent::line::AgentFrame;
use meridian_proto::node::control::FromNode;
use tokio::sync::{mpsc, watch};

/// As long as a write on the wire may take before the line gives up on it.
const SEND_TIMEOUT: Duration = Duration::from_secs(5);

#[derive(Debug, Clone)]
pub struct Outbox {
    ready: watch::Receiver<bool>,
    frames: mpsc::Sender<String>,
}

impl Outbox {
    pub fn new(ready: watch::Receiver<bool>, frames: mpsc::Sender<String>) -> Self {
        Self { ready, frames }
    }

    pub async fn send(&self, frame: AgentFrame) -> bool {
        if !*self.ready.borrow() {
            return false;
        }
        let text = match serde_json::to_string(&FromNode::from(frame)) {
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
