//! Traffic is live only: a backlog's lines stop here.

use meridian_proto::access::{ACCESS_MSG, AccessLine};
use tokio::time::Instant;
use uuid::Uuid;

use super::Hub;
use super::frames::{Batch, Sourced, to_page};

pub const FLEET: &str = "fleet";

fn is_request(message: &str) -> bool {
    // Cheap checks first: most lines aren't requests.
    message.starts_with('{')
        && message.contains(ACCESS_MSG)
        && serde_json::from_str::<AccessLine>(message).is_ok_and(|line| line.msg == ACCESS_MSG)
}

impl Hub {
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
