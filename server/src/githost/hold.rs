//! Holding back after GitHub says too many requests. GitHub counts requests
//! per token's owner, and may block an integration that keeps asking after
//! it was told to stop, so nothing is sent until the hold ends.

use std::time::Duration;

use reqwest::StatusCode;
use reqwest::header::{HeaderMap, RETRY_AFTER};
use time::OffsetDateTime;

/// The shortest hold: the minute GitHub's guide advises when it says no
/// more.
const MIN: Duration = Duration::from_mins(1);
/// The longest hold: the hourly limit resets within the hour, so longer is a
/// bad header.
const MAX: Duration = Duration::from_hours(1);

const REMAINING: &str = "x-ratelimit-remaining";
const RESET: &str = "x-ratelimit-reset";

/// Until when nothing is sent.
#[derive(Debug, Default)]
pub struct Hold {
    until: Option<OffsetDateTime>,
}

impl Hold {
    /// The end of the hold, while one is in force at `now`.
    pub fn check(&mut self, now: OffsetDateTime) -> Option<OffsetDateTime> {
        match self.until {
            Some(until) if now < until => Some(until),
            _ => {
                self.until = None;
                None
            }
        }
    }

    /// Holds until the time the answer's headers give, and returns the end
    /// of the hold, never earlier than one already in force.
    pub fn start(&mut self, headers: &HeaderMap, now: OffsetDateTime) -> OffsetDateTime {
        let until = now + hold_for(headers, now);
        let until = self.until.map_or(until, |current| current.max(until));
        self.until = Some(until);
        until
    }
}

/// `Retry-After` when GitHub sends it; else, when the hour's requests are
/// used up, until the hourly reset; then clamped to a minute and an hour.
/// Every answer carries `x-ratelimit-reset`, but it is the hourly limit's: a
/// secondary limit without `Retry-After` waits the minute.
fn hold_for(headers: &HeaderMap, now: OffsetDateTime) -> Duration {
    let header = |name| headers.get(name).and_then(|v| v.to_str().ok());
    let wait = if let Some(after) = header(RETRY_AFTER.as_str()) {
        Duration::from_secs(after.trim().parse().unwrap_or(0))
    } else if header(REMAINING) == Some("0") {
        let reset = header(RESET)
            .and_then(|r| r.parse::<i64>().ok())
            .unwrap_or(0);
        u64::try_from(reset - now.unix_timestamp()).map_or(Duration::ZERO, Duration::from_secs)
    } else {
        Duration::ZERO
    };
    wait.clamp(MIN, MAX)
}

/// What an answer says about the rate limit.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Limit {
    /// Nothing to hold for.
    Fine,
    /// The answer worked, but it used the hour's last request.
    Exhausted,
    /// GitHub refused the request for the rate limit: a 429, or a 403 that
    /// says so.
    Refused,
}

/// Reads the rate limit off an answer; `message` is GitHub's message in
/// its body, if any.
pub fn limit(status: StatusCode, headers: &HeaderMap, message: &str) -> Limit {
    let exhausted = headers.get(REMAINING).is_some_and(|v| v == "0");
    let says_limit = || {
        let m = message.to_lowercase();
        ["rate limit exceeded", "secondary rate limit", "abuse"]
            .iter()
            .any(|phrase| m.contains(phrase))
    };
    match status {
        StatusCode::TOO_MANY_REQUESTS => Limit::Refused,
        StatusCode::FORBIDDEN if exhausted || says_limit() => Limit::Refused,
        _ if exhausted => Limit::Exhausted,
        _ => Limit::Fine,
    }
}
