use std::time::Duration;

/// Doubles `base` with each failure, scaled by [0.8, 1.2) so a fleet started together drifts
/// apart, and never past `max`.
pub fn backoff(base: Duration, max: Duration, failures: u32) -> Duration {
    let wait = base.saturating_mul(2_u32.saturating_pow(failures)).min(max);
    wait.mul_f64(0.8 + 0.4 * rand::random::<f64>()).min(max)
}
