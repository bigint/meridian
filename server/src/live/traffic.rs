//! The Traffic page's live feed: the proxy's request lines, picked out of its
//! proxies' log batches. Traffic is live only: a backlog's lines stop here.

use meridian_proto::access::{ACCESS_MSG, AccessLine};
use tokio::time::Instant;
use uuid::Uuid;

use super::Hub;
use super::frames::{Batch, Sourced, to_page};

/// The Traffic page's subject: every service's requests.
pub const FLEET: &str = "fleet";

/// Whether a proxy log line is a request line.
fn is_request(message: &str) -> bool {
    // Cheap checks first: most lines aren't requests.
    message.starts_with('{')
        && message.contains(ACCESS_MSG)
        && serde_json::from_str::<AccessLine>(message).is_ok_and(|line| line.msg == ACCESS_MSG)
}

impl Hub {
    /// Hands a batch from server `server`'s proxy (placement `proxy`) to the
    /// Traffic page's readers: every request line, and the batch's notices.
    pub(super) fn relay_traffic(&self, server: Uuid, proxy: Uuid, mut batch: Batch) {
        let now = Instant::now();
        if !self.registry().leases.traffic_read(FLEET, server, now) {
            return;
        }
        if batch.backlog {
            batch.lines.clear();
            batch.backlog = false;
        } else {
            batch.lines.retain(|line| is_request(&line.m));
        }
        if batch.lines.is_empty() && !batch.has_status() {
            return;
        }
        let message = to_page(
            "traffic",
            Sourced {
                batch: &batch,
                source: proxy,
            },
        );
        self.registry().traffic.send(FLEET, &message);
    }
}
