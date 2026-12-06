//! The proxy's access lines as rows of the http table, filed under the
//! container each request was proxied to.

use std::collections::HashMap;
use std::sync::Arc;

use meridian_proto::access::{ACCESS_MSG, AccessLine};
use meridian_proto::agent::telemetry::{HttpRow, Ids};
use time::OffsetDateTime;
use tokio::sync::watch;

use crate::agent::containers::{is_hex, label_ids};
use crate::agent::docker::{Docker, DockerError};

/// The most targets one proxy stream looks up itself.
const MAX_CACHE: usize = 1024;
/// The `service` of a request the proxy forwarded to another node's proxy,
/// which logs it there.
const REMOTE: &str = "remote";

/// A container the proxy routes to.
#[derive(Debug, Clone, Default)]
pub struct Target {
    /// The full container id; empty for one that doesn't exist.
    pub id: String,
    pub ids: Ids,
}

/// What the proxy's targets name: every container by its 12-digit id.
pub type Targets = HashMap<String, Target>;

/// What becomes of one line.
pub enum Verdict<R> {
    Ship(R),
    /// Not the table's: never shipped, and no drop.
    Skip,
    /// The table's, but it can't ship: a drop.
    Drop,
}

/// Turns one proxy stream's lines into http rows.
pub struct Requests {
    docker: Docker,
    targets: watch::Receiver<Arc<Targets>>,
    /// Targets missing from the list, inspected here.
    cache: HashMap<String, Target>,
}

impl Requests {
    pub fn new(docker: Docker, targets: watch::Receiver<Arc<Targets>>) -> Self {
        Self {
            docker,
            targets,
            cache: HashMap::new(),
        }
    }

    /// `message`, stamped `ts`, as a row when it is a request the proxy forwarded
    /// to one of this node's service containers. The proxy's own lines, requests
    /// forwarded to another node, and requests to a target that isn't a
    /// service's container are skipped. A request line that can't be read,
    /// or whose container can't be found, is dropped.
    pub async fn row(&mut self, ts: OffsetDateTime, message: &str) -> Verdict<HttpRow> {
        if !message.contains(&format!("\"{ACCESS_MSG}\"")) {
            return Verdict::Skip;
        }
        let line: AccessLine = match serde_json::from_str(message) {
            Ok(line) => line,
            // Cut at the message limit, most likely.
            Err(_) if message.contains(&format!("\"msg\":\"{ACCESS_MSG}\"")) => {
                return Verdict::Drop;
            }
            Err(_) => return Verdict::Skip,
        };
        if line.msg != ACCESS_MSG || line.service == REMOTE {
            return Verdict::Skip;
        }
        let target = match self.target(&line.target).await {
            Verdict::Ship(target) => target,
            Verdict::Skip => return Verdict::Skip,
            Verdict::Drop => return Verdict::Drop,
        };
        Verdict::Ship(HttpRow {
            ts,
            container: target.id,
            ids: target.ids,
            method: line.method,
            host: line.host,
            path: line.path,
            query: line.query,
            status: line.status,
            duration_us: line.duration / 1000,
            rx_bytes: line.req_content_length,
            tx_bytes: line.resp_content_length,
            client_ip: line.client_ip,
            country: line.country,
            user_agent: line.user_agent,
            proto: line.proto,
            cf_ray: line.cf_ray,
            trace: line.trace,
        })
    }

    /// The container a target (`<12-digit id>:<port>`) names: from the
    /// follower's map, else inspected (Docker takes the prefix) and
    /// remembered. A target that isn't container-shaped, or a container
    /// without a service id, is skipped; one that can't be found is dropped.
    async fn target(&mut self, raw: &str) -> Verdict<Target> {
        let Some((id, _port)) = raw.rsplit_once(':') else {
            return Verdict::Skip;
        };
        if id.len() != 12 || !is_hex(id) {
            return Verdict::Skip;
        }
        let known = self
            .targets
            .borrow()
            .get(id)
            .cloned()
            .or_else(|| self.cache.get(id).cloned());
        let target = if let Some(target) = known {
            target
        } else {
            let target = match self.docker.inspect(id).await {
                Ok(inspected) if inspected.id.starts_with(id) => Target {
                    id: inspected.id,
                    ids: label_ids(&inspected.labels),
                },
                Ok(_) | Err(DockerError::NotFound) => Target::default(),
                // Docker failed: ask again next time.
                Err(_) => return Verdict::Drop,
            };
            if self.cache.len() >= MAX_CACHE {
                self.cache.clear();
            }
            self.cache.insert(id.to_owned(), target.clone());
            target
        };
        if target.id.is_empty() {
            Verdict::Drop
        } else if target.ids.service.is_nil() {
            Verdict::Skip
        } else {
            Verdict::Ship(target)
        }
    }
}
