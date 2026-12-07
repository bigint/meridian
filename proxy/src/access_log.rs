use meridian_proto::access::AccessLine;
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;

use crate::stdout::Stdout;

#[derive(Debug, Clone)]
pub struct AccessLog {
    out: Stdout,
}

impl AccessLog {
    pub fn new(out: Stdout) -> Self {
        Self { out }
    }

    /// Sent as one line, so it never interleaves with the proxy's own logs.
    pub fn write(&self, line: &AccessLine) {
        // Strings, integers and a string map: it always serializes.
        let Ok(mut bytes) = serde_json::to_vec(line) else {
            return;
        };
        bytes.push(b'\n');
        self.out.send(bytes);
    }
}

pub fn now() -> String {
    OffsetDateTime::now_utc()
        .format(&Rfc3339)
        .unwrap_or_default()
}
