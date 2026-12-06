//! Durations written as `1m25s`, `30s` or `500ms`: how meridian-node's and
//! the proxy's logs and errors show a duration.

use std::time::Duration;

/// `d` written as `1m25s`, `2m0s`, `1.5s` or `500ms`.
pub fn format_duration(d: Duration) -> String {
    if d.is_zero() {
        return "0s".to_owned();
    }
    if d < Duration::from_secs(1) {
        let nanos = d.subsec_nanos();
        return if nanos.is_multiple_of(1_000_000) {
            format!("{}ms", nanos / 1_000_000)
        } else if nanos.is_multiple_of(1_000) {
            format!("{}µs", nanos / 1_000)
        } else {
            format!("{nanos}ns")
        };
    }
    let secs = d.as_secs();
    let (hours, minutes, seconds) = (secs / 3600, secs / 60 % 60, secs % 60);
    let fraction = match d.subsec_nanos() {
        0 => String::new(),
        n => {
            let digits = format!("{n:09}");
            format!(".{}", digits.trim_end_matches('0'))
        }
    };
    let seconds = format!("{seconds}{fraction}s");
    match (hours, minutes) {
        (0, 0) => seconds,
        (0, m) => format!("{m}m{seconds}"),
        (h, m) => format!("{h}h{m}m{seconds}"),
    }
}
