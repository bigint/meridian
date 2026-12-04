//! Whether anyone is watching. Meridian extends a lease with relative
//! seconds, so the two hosts' clocks never meet.

use std::time::Duration;

use tokio::time::Instant;

/// How far one message can extend a lease.
const MAX_LEASE: Duration = Duration::from_secs(120);

#[derive(Debug, Clone, Copy, Default)]
pub struct Lease {
    until: Option<Instant>,
}

impl Lease {
    /// `until = max(until, now + min(seconds, 120 s))`.
    pub fn watch(&mut self, seconds: u32) {
        let until = Instant::now() + Duration::from_secs(seconds.into()).min(MAX_LEASE);
        if self.until.is_none_or(|current| until > current) {
            self.until = Some(until);
        }
    }

    pub fn live(&self) -> bool {
        self.until.is_some_and(|until| Instant::now() < until)
    }
}
