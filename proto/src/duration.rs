//! Durations in Go's `time.ParseDuration` syntax, such as `1m25s`, `30s` or
//! `1.5h`: how meridian-node's and the agent's flags and environment take a duration,
//! and how meridian-node passes one to the proxy's CLI.

use std::time::Duration;

#[derive(Debug, thiserror::Error, PartialEq, Eq)]
pub enum DurationError {
    #[error("invalid duration {0:?}")]
    Invalid(String),
    #[error("missing unit in duration {0:?}")]
    MissingUnit(String),
    #[error("unknown unit {unit:?} in duration {input:?}")]
    UnknownUnit { unit: String, input: String },
    #[error("duration {0:?} is too long")]
    Overflow(String),
}

/// Fraction digits past this many are below a nanosecond for every unit and
/// are ignored, which also keeps the arithmetic inside `u128`.
const MAX_FRACTION_DIGITS: usize = 18;

/// Parses one or more `<number>[.<fraction>]<unit>` with units `ns`, `us`
/// (or `µs`), `ms`, `s`, `m` and `h`, or a bare `0`. A sign is rejected:
/// Meridian's durations are never negative.
pub fn parse_go_duration(input: &str) -> Result<Duration, DurationError> {
    if input == "0" {
        return Ok(Duration::ZERO);
    }
    let invalid = || DurationError::Invalid(input.to_owned());
    let overflow = || DurationError::Overflow(input.to_owned());
    if input.is_empty() {
        return Err(invalid());
    }

    let mut rest = input;
    let mut nanos: u128 = 0;
    while !rest.is_empty() {
        let (whole, after) = split_digits(rest);
        let (fraction, after) = match after.strip_prefix('.') {
            Some(after) => split_digits(after),
            None => ("", after),
        };
        if whole.is_empty() && fraction.is_empty() {
            return Err(invalid());
        }
        let unit_end = after
            .find(|c: char| c.is_ascii_digit() || c == '.')
            .unwrap_or(after.len());
        let (unit, after) = after.split_at(unit_end);
        let scale: u128 = match unit {
            "ns" => 1,
            "us" | "µs" | "μs" => 1_000,
            "ms" => 1_000_000,
            "s" => 1_000_000_000,
            "m" => 60_000_000_000,
            "h" => 3_600_000_000_000,
            "" => return Err(DurationError::MissingUnit(input.to_owned())),
            _ => {
                return Err(DurationError::UnknownUnit {
                    unit: unit.to_owned(),
                    input: input.to_owned(),
                });
            }
        };

        if !whole.is_empty() {
            let value: u128 = whole.parse().map_err(|_| overflow())?;
            nanos = value
                .checked_mul(scale)
                .and_then(|v| nanos.checked_add(v))
                .ok_or_else(overflow)?;
        }
        let fraction = &fraction[..fraction.len().min(MAX_FRACTION_DIGITS)];
        if !fraction.is_empty() {
            let value: u128 = fraction.parse().map_err(|_| invalid())?;
            let digits = u32::try_from(fraction.len()).map_err(|_| invalid())?;
            nanos = nanos
                .checked_add(value * scale / 10u128.pow(digits))
                .ok_or_else(overflow)?;
        }
        rest = after;
    }

    let nanos = u64::try_from(nanos).map_err(|_| overflow())?;
    Ok(Duration::from_nanos(nanos))
}

fn split_digits(s: &str) -> (&str, &str) {
    let end = s.find(|c: char| !c.is_ascii_digit()).unwrap_or(s.len());
    s.split_at(end)
}

/// `d` the way Go prints a duration: `1m25s`, `2m0s`, `1.5s`, `500ms`.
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
