//! The access log: one compact JSON line per proxied request, on stdout,
//! where the agent reads it back from the proxy's container logs.

use std::io::{self, Stdout, Write as _};
use std::sync::Arc;

use meridian_proto::access::AccessLine;
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;

/// Writes access lines. Cheap to clone: every clone writes to the same
/// stdout.
#[derive(Debug, Clone)]
pub struct AccessLog {
    out: Arc<Stdout>,
}

impl AccessLog {
    pub fn new() -> Self {
        Self {
            out: Arc::new(io::stdout()),
        }
    }

    /// Writes `line` and a newline under one lock on stdout, so lines never
    /// interleave with each other or with the proxy's own logs.
    pub fn write(&self, line: &AccessLine) {
        // An `AccessLine` is strings, integers and a string map: it always
        // serializes.
        let Ok(mut bytes) = serde_json::to_vec(line) else {
            return;
        };
        bytes.push(b'\n');
        // A closed or full stdout must not take the proxy down; the line is
        // lost either way.
        let _ = self.out.lock().write_all(&bytes);
    }
}

/// Now, in RFC 3339 with nanoseconds, in UTC.
pub fn now() -> String {
    OffsetDateTime::now_utc()
        .format(&Rfc3339)
        .unwrap_or_default()
}
