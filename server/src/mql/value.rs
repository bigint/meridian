//! A comparison's value, checked for its field and read into the type it is
//! compared as. A service's or server's name is resolved later, against the
//! scope the query runs in.

use super::fields::{Kind, LEVELS, STREAMS};
use super::lexer::Op;
use super::quote::quote;
use super::{Code, Error, regex};

/// A value as it is compared.
#[derive(Clone, Debug, PartialEq)]
pub(super) enum Value {
    /// Text: a name, a level, a stream, a prefix, an attribute; in capitals
    /// for a field kept in capitals.
    Text(String),
    /// A regular expression, checked.
    Regex(String),
    /// A deployment's id.
    Id(u64),
    /// A status code, 100 to 599.
    Status(u16),
    /// A class of statuses: 5 is 500 to 599.
    StatusClass(u16),
    /// A duration in microseconds.
    Micros(u64),
    /// An attribute compared as a number.
    Number(f64),
}

/// `raw`, the value at `pos` compared with `op` on a field of `kind`, as it
/// is compared.
pub(super) fn convert(kind: Kind, op: Op, raw: &str, pos: usize) -> Result<Value, Error> {
    let bad = |message: String| Error::at(Code::BadValue, pos, message);
    if op.is_regex() {
        return match regex::check(raw) {
            Ok(()) => Ok(Value::Regex(raw.to_owned())),
            Err(err) => Err(bad(format!(
                "{} isn't a regular expression: {err}",
                quote(raw)
            ))),
        };
    }
    match kind {
        Kind::Level if !LEVELS.contains(&raw) => {
            Err(bad("level is debug, info, warn or error".to_owned()))
        }
        Kind::Stream if !STREAMS.contains(&raw) => {
            Err(bad("stream is stdout or stderr".to_owned()))
        }
        Kind::Upper => Ok(Value::Text(upper(raw))),
        Kind::Deployment => digits(raw.strip_prefix('#').unwrap_or(raw))
            .map(Value::Id)
            .ok_or_else(|| bad("deployment takes an id, like 42 or #42".to_owned())),
        Kind::Replica if raw.is_empty() => Err(bad(
            "replica takes a container id or its first characters".to_owned(),
        )),
        Kind::Status => status(raw).ok_or_else(|| {
            bad("status takes a code from 100 to 599, or a class like 5xx".to_owned())
        }),
        Kind::Duration => micros(raw).map(Value::Micros).ok_or_else(|| {
            bad("duration takes a number and a unit, like 250ms or 1.5s".to_owned())
        }),
        Kind::Attr if op.is_ordering() => number(raw).map(Value::Number).ok_or_else(|| {
            bad(format!(
                "{} compares attributes as numbers; {} isn't one",
                op.as_str(),
                quote(raw)
            ))
        }),
        _ => Ok(Value::Text(raw.to_owned())),
    }
}

/// `s` in capitals, character by character: a character whose capital is
/// more than one character (ß) stays as it is.
fn upper(s: &str) -> String {
    s.chars()
        .map(|c| {
            let mut up = c.to_uppercase();
            match (up.next(), up.next()) {
                (Some(u), None) => u,
                _ => c,
            }
        })
        .collect()
}

/// `s` as a decimal number: digits only, no sign, no more than fits.
pub(super) fn digits(s: &str) -> Option<u64> {
    if s.is_empty() || !s.bytes().all(|b| b.is_ascii_digit()) {
        return None;
    }
    s.parse().ok()
}

/// A status code, or a class like `5xx`.
fn status(v: &str) -> Option<Value> {
    if let [class @ b'1'..=b'5', rest @ ..] = v.as_bytes()
        && rest.eq_ignore_ascii_case(b"xx")
    {
        return Some(Value::StatusClass(u16::from(class - b'0')));
    }
    digits(v)
        .filter(|n| (100..=599).contains(n))
        .and_then(|n| u16::try_from(n).ok())
        .map(Value::Status)
}

/// `v`, a number and a unit (us, µs, ms, s or m), in microseconds.
fn micros(v: &str) -> Option<u64> {
    const UNITS: [(&str, f64); 5] = [
        ("us", 1.0),
        ("µs", 1.0),
        ("ms", 1e3),
        ("s", 1e6),
        ("m", 60e6),
    ];
    let (num, per) = UNITS
        .iter()
        .find_map(|(suffix, per)| v.strip_suffix(suffix).map(|num| (num, *per)))?;
    let n = number(num)?;
    let us = n * per;
    // i64::MAX as a float: the most a duration may be.
    #[allow(clippy::cast_precision_loss, reason = "a bound, not a value")]
    let most = i64::MAX as f64;
    if n < 0.0 || us > most {
        return None;
    }
    #[allow(
        clippy::cast_possible_truncation,
        clippy::cast_sign_loss,
        reason = "checked above: a finite number from 0 to i64::MAX"
    )]
    Some(us.round() as u64)
}

/// `s` as a finite number.
fn number(s: &str) -> Option<f64> {
    s.parse::<f64>().ok().filter(|n| n.is_finite())
}
