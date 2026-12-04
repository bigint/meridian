//! JSON exactly as Go's `encoding/json` writes it, and the serde helper for
//! Go's nil slices and maps.
//!
//! `serde_json` and Go agree on almost every byte. They differ in two places:
//! Go escapes `<`, `>`, `&`, U+2028 and U+2029 inside strings, and Go writes
//! a whole float without `.0` and a very large or very small one as `1e+21`
//! or `1e-7`. Every reader parses both alike, so a body may be sent either
//! way; but a hash taken over JSON (a unit's fingerprint, a desired state's
//! revision) is only Go's when the bytes are, so those use [`to_vec`].

use std::collections::BTreeMap;
use std::fmt::{Display, LowerExp};
use std::io::{self, Write};

use serde::{Deserialize, Deserializer, Serialize};
use serde_json::ser::Formatter;

/// `value` as Go's `json.Marshal` would write it: compact, fields in
/// declaration order, map keys sorted (as `BTreeMap` keeps them).
pub fn to_vec<T: Serialize + ?Sized>(value: &T) -> serde_json::Result<Vec<u8>> {
    let mut out = Vec::with_capacity(128);
    to_writer(&mut out, value)?;
    Ok(out)
}

/// [`to_vec`], as a string.
pub fn to_string<T: Serialize + ?Sized>(value: &T) -> serde_json::Result<String> {
    let bytes = to_vec(value)?;
    // serde_json writes only UTF-8, and the escapes added here are ASCII.
    String::from_utf8(bytes).map_err(|err| serde::ser::Error::custom(err.utf8_error()))
}

/// [`to_vec`], into `writer`.
pub fn to_writer<W: Write, T: Serialize + ?Sized>(writer: W, value: &T) -> serde_json::Result<()> {
    let mut serializer = serde_json::Serializer::with_formatter(writer, GoFormatter);
    value.serialize(&mut serializer)
}

/// Reads `null` as the empty value. A nil Go slice or map encodes as `null`
/// rather than `[]` or `{}`, so every slice or map field Go writes without
/// `omitempty` takes this: `#[serde(deserialize_with = "null_as_default")]`.
pub fn null_as_default<'de, D, T>(deserializer: D) -> Result<T, D::Error>
where
    D: Deserializer<'de>,
    T: Default + Deserialize<'de>,
{
    Ok(Option::<T>::deserialize(deserializer)?.unwrap_or_default())
}

/// [`null_as_default`] for a map of lists, whose values Go may also have
/// left nil: `null`, or a `null` value, reads as empty.
pub fn null_values_as_default<'de, D, K, V>(deserializer: D) -> Result<BTreeMap<K, V>, D::Error>
where
    D: Deserializer<'de>,
    K: Ord + Deserialize<'de>,
    V: Default + Deserialize<'de>,
{
    let map = Option::<BTreeMap<K, Option<V>>>::deserialize(deserializer)?.unwrap_or_default();
    Ok(map
        .into_iter()
        .map(|(key, value)| (key, value.unwrap_or_default()))
        .collect())
}

/// `serde_json`'s compact output with Go's string escapes and float forms.
#[derive(Debug, Clone, Copy)]
struct GoFormatter;

impl Formatter for GoFormatter {
    fn write_f64<W: ?Sized + Write>(&mut self, writer: &mut W, value: f64) -> io::Result<()> {
        // serde_json writes NaN and infinities as null before it gets here.
        let abs = value.abs();
        write_float(writer, value, abs > 0.0 && !(1e-6..1e21).contains(&abs))
    }

    fn write_f32<W: ?Sized + Write>(&mut self, writer: &mut W, value: f32) -> io::Result<()> {
        let abs = value.abs();
        write_float(writer, value, abs > 0.0 && !(1e-6..1e21).contains(&abs))
    }

    fn write_string_fragment<W: ?Sized + Write>(
        &mut self,
        writer: &mut W,
        fragment: &str,
    ) -> io::Result<()> {
        let mut rest = fragment;
        while let Some(at) = rest.find(['<', '>', '&', '\u{2028}', '\u{2029}']) {
            let (before, from) = rest.split_at(at);
            let Some(c) = from.chars().next() else { break };
            writer.write_all(before.as_bytes())?;
            write!(writer, "\\u{:04x}", u32::from(c))?;
            rest = &from[c.len_utf8()..];
        }
        writer.write_all(rest.as_bytes())
    }
}

/// Writes `value` with the fewest digits that read back the same, as Go
/// does: plain decimal, or with `exponent` Go's `1e+21` and `1.5e-7` (Rust
/// leaves out the `+`).
fn write_float<W, F>(writer: &mut W, value: F, exponent: bool) -> io::Result<()>
where
    W: ?Sized + Write,
    F: Display + LowerExp,
{
    if !exponent {
        return write!(writer, "{value}");
    }
    let text = format!("{value:e}");
    match text.split_once('e') {
        Some((mantissa, power)) if !power.starts_with('-') => {
            write!(writer, "{mantissa}e+{power}")
        }
        _ => writer.write_all(text.as_bytes()),
    }
}
