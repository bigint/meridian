use std::time::Duration;

pub const MAX_BACKOFF: Duration = Duration::from_mins(5);

/// Doubles `base` with each failure, scaled by [0.8, 1.2) so a fleet started together drifts
/// apart, and never past `max`.
pub fn backoff(base: Duration, max: Duration, failures: u32) -> Duration {
    let wait = base.saturating_mul(2_u32.saturating_pow(failures)).min(max);
    wait.mul_f64(0.8 + 0.4 * rand::random::<f64>()).min(max)
}

/// A `Retry-After` in seconds; none is zero.
pub fn retry_after(value: Option<&str>) -> Duration {
    value
        .and_then(|value| value.trim().parse::<u64>().ok())
        .map_or(Duration::ZERO, |secs| {
            Duration::from_secs(secs).min(MAX_BACKOFF)
        })
}
