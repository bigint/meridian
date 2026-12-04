//! A container's log budget: a token bucket clocked by the lines' own
//! stamps, so it measures what a container wrote, not when the agent got to
//! read it. A backlog read late is judged as if the lines were live.

use time::OffsetDateTime;

/// Bytes a second a container may log, averaged over [`WINDOW_SECONDS`].
const RATE: f64 = 1_048_576.0;
const WINDOW_SECONDS: f64 = 10.0;

#[derive(Debug, Clone)]
pub struct ByteBudget {
    tokens: f64,
    /// The newest line stamp seen.
    at: Option<OffsetDateTime>,
}

impl Default for ByteBudget {
    fn default() -> Self {
        Self {
            tokens: RATE * WINDOW_SECONDS,
            at: None,
        }
    }
}

impl ByteBudget {
    /// Spends `n` bytes for a line stamped `at`, if the budget has them.
    /// Lines stamped before the newest seen (stdout and stderr interleave)
    /// add nothing.
    #[expect(clippy::cast_precision_loss, reason = "a line is at most a few KiB")]
    pub fn take(&mut self, at: OffsetDateTime, n: usize) -> bool {
        if let Some(prev) = self.at {
            let elapsed = (at - prev).as_seconds_f64();
            if elapsed > 0.0 {
                self.tokens = (self.tokens + elapsed * RATE).min(RATE * WINDOW_SECONDS);
            }
        }
        if self.at.is_none_or(|prev| at > prev) {
            self.at = Some(at);
        }
        let n = n as f64;
        if self.tokens < n {
            return false;
        }
        self.tokens -= n;
        true
    }
}
