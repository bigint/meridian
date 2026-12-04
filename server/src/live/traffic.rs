//! The Traffic page's live feed: the proxy's request lines, picked out of its
//! proxies' log batches. Traffic is live only: a backlog's lines stop here.

use std::fmt;

use serde::Serialize;
use serde::de::{self, Deserializer, IgnoredAny, MapAccess, Visitor};
use tokio::time::Instant;

use super::Hub;
use super::frames::{Batch, Line, to_page};

/// The Traffic page's subject: every service's requests.
pub const FLEET: &str = "fleet";

/// The service a proxy request line was logged under: its lines are one
/// JSON object whose `msg` is `"Request"`. `None` for any other line.
pub fn request_service(message: &str) -> Option<String> {
    if !message.starts_with('{') || !message.contains("\"Request\"") {
        return None;
    }
    let line: RequestLine = serde_json::from_str(message).ok()?;
    (line.msg.as_deref() == Some("Request")).then(|| line.service.unwrap_or_default())
}

/// The two keys of a request line that matter. The proxy repeats keys for the
/// headers it logs, so the last of each wins, as Go's decoder has it.
#[derive(Default)]
struct RequestLine {
    msg: Option<String>,
    service: Option<String>,
}

impl<'de> serde::Deserialize<'de> for RequestLine {
    fn deserialize<D: Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        deserializer.deserialize_map(RequestLineVisitor)
    }
}

struct RequestLineVisitor;

impl<'de> Visitor<'de> for RequestLineVisitor {
    type Value = RequestLine;

    fn expecting(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str("a request line")
    }

    fn visit_map<A: MapAccess<'de>>(self, mut map: A) -> Result<RequestLine, A::Error> {
        let mut line = RequestLine::default();
        while let Some(key) = map.next_key::<String>()? {
            let slot = match key.as_str() {
                "msg" => &mut line.msg,
                "service" => &mut line.service,
                _ => {
                    map.next_value::<IgnoredAny>()?;
                    continue;
                }
            };
            // A null leaves the value as it was; anything but a string
            // isn't a request line.
            if let Some(text) = map.next_value::<Option<String>>()? {
                *slot = Some(text);
            }
        }
        Ok(line)
    }

    fn visit_unit<E: de::Error>(self) -> Result<RequestLine, E> {
        Ok(RequestLine::default())
    }
}

/// A proxy's batch as the Traffic page reads it.
#[derive(Serialize)]
struct TrafficBatch<'a> {
    container: &'a str,
    source: i64,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    lines: Vec<&'a Line>,
    #[serde(skip_serializing_if = "is_zero")]
    dropped: u64,
    #[serde(skip_serializing_if = "is_false")]
    ended: bool,
    #[serde(skip_serializing_if = "is_false")]
    off: bool,
    #[serde(skip_serializing_if = "str::is_empty")]
    refused: &'a str,
}

#[expect(
    clippy::trivially_copy_pass_by_ref,
    reason = "serde's skip_serializing_if passes a reference"
)]
fn is_false(value: &bool) -> bool {
    !*value
}

#[expect(
    clippy::trivially_copy_pass_by_ref,
    reason = "serde's skip_serializing_if passes a reference"
)]
fn is_zero(value: &u64) -> bool {
    *value == 0
}

impl Hub {
    /// Hands a batch from server `server`'s proxy (placement `proxy`) to the
    /// Traffic page's readers: every request line, and the batch's notices.
    pub(super) fn relay_traffic(&self, server: i64, proxy: i64, batch: &Batch) {
        let now = Instant::now();
        if !self.registry().leases.traffic_read(FLEET, server, now) {
            return;
        }
        let lines: Vec<&Line> = if batch.backlog {
            Vec::new()
        } else {
            batch
                .lines
                .iter()
                .filter(|l| request_service(&l.m).is_some())
                .collect()
        };
        if lines.is_empty() && !batch.has_status() {
            return;
        }
        let message = to_page(
            "traffic",
            TrafficBatch {
                container: &batch.container,
                source: proxy,
                lines,
                dropped: batch.dropped,
                ended: batch.ended,
                off: batch.off,
                refused: &batch.refused,
            },
        );
        self.registry().traffic.send(FLEET, &message);
    }
}
