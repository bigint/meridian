//! Waiting between attempts, for everything that calls Meridian: jitter,
//! doubling backoff, and Meridian's `Retry-After`.

use std::time::{Duration, SystemTime};

/// The longest any backoff waits.
pub const MAX_BACKOFF: Duration = Duration::from_mins(5);

/// A number in `[0, 1)` for jitter.
pub fn unit() -> f64 {
    rand::random::<f64>()
}

/// `d` scaled by a factor in `[0.8, 1.2)` from `r` in `[0, 1)`, so a fleet
/// started together drifts apart.
pub fn jittered(d: Duration, r: f64) -> Duration {
    d.mul_f64(0.8 + 0.4 * r)
}

/// `d` doubled `n` times, but no more than `ceiling`.
pub fn doubled(d: Duration, ceiling: Duration, n: u32) -> Duration {
    let mut d = d;
    for _ in 0..n {
        if d >= ceiling {
            break;
        }
        d = d.saturating_mul(2);
    }
    d.min(ceiling)
}

/// The snapshot interval doubled per consecutive failure and jittered.
/// After a failure it is never more than [`MAX_BACKOFF`]; with none it is the
/// interval as configured, however long.
pub fn next_delay(interval: Duration, failures: u32, r: f64) -> Duration {
    if failures == 0 {
        return jittered(interval, r);
    }
    jittered(doubled(interval, MAX_BACKOFF, failures), r).min(MAX_BACKOFF)
}

/// A `Retry-After` header: delay-seconds or an HTTP date, at most
/// [`MAX_BACKOFF`]. Anything else, or a date already past, is zero.
pub fn retry_after(value: Option<&str>) -> Duration {
    let Some(value) = value.map(str::trim) else {
        return Duration::ZERO;
    };
    if let Ok(secs) = value.parse::<i64>() {
        let secs = u64::try_from(secs).unwrap_or(0);
        return Duration::from_secs(secs).min(MAX_BACKOFF);
    }
    httpdate::parse_http_date(value)
        .ok()
        .and_then(|at| at.duration_since(SystemTime::now()).ok())
        .map_or(Duration::ZERO, |wait| wait.min(MAX_BACKOFF))
}
