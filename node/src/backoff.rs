use std::time::{Duration, SystemTime};

pub const MAX_BACKOFF: Duration = Duration::from_mins(5);

pub fn unit() -> f64 {
    rand::random::<f64>()
}

/// Scales `d` by [0.8, 1.2) so a fleet started together drifts apart.
pub fn jittered(d: Duration, r: f64) -> Duration {
    d.mul_f64(0.8 + 0.4 * r)
}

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

pub fn next_delay(interval: Duration, failures: u32, r: f64) -> Duration {
    if failures == 0 {
        return jittered(interval, r);
    }
    jittered(doubled(interval, MAX_BACKOFF, failures), r).min(MAX_BACKOFF)
}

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
