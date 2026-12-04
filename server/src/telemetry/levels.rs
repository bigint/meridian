//! A log line's level and attributes, as history keeps them.

use std::collections::BTreeMap;

use serde_json::value::RawValue;

/// The most attributes a line keeps, and the longest value (and key).
const MAX_ATTR_KEYS: usize = 64;
const MAX_ATTR_VALUE: usize = 1 << 10;

/// The words a line may start with to say its level.
const LEADING: [&str; 7] = [
    "debug", "info", "warn", "warning", "error", "fatal", "panic",
];

/// A log line's attributes: a JSON line's fields, nested keys joined with
/// `.`, sorted.
pub type Attributes = BTreeMap<String, String>;

/// A line's level and attributes. A JSON object's `level`, `severity` or
/// `lvl` field decides the level; else a leading DEBUG, INFO, WARN, ERROR,
/// FATAL or PANIC word; else info for stdout and error for stderr. A line
/// that is a JSON object also has its fields as attributes, at most 64,
/// values cut at 1 KiB; any other line has none.
pub fn level(line: &str, stream: &str) -> (&'static str, Option<Attributes>) {
    let trimmed = line.trim();
    if trimmed.starts_with('{')
        && let Ok(object) = serde_json::from_str::<BTreeMap<String, &RawValue>>(trimmed)
    {
        let mut attributes = Attributes::new();
        flatten(&mut attributes, "", &object);
        let named = ["level", "severity", "lvl"]
            .into_iter()
            .filter_map(|key| object.get(key))
            .filter_map(|raw| serde_json::from_str::<String>(raw.get()).ok())
            .find_map(|word| normalize(&word));
        let level = named.unwrap_or_else(|| fallback(trimmed, stream));
        return (level, Some(attributes));
    }
    (fallback(line, stream), None)
}

/// The level of a line that doesn't name one in JSON.
fn fallback(line: &str, stream: &str) -> &'static str {
    if let Some(level) = leading(line).and_then(normalize) {
        return level;
    }
    if stream == "stderr" { "error" } else { "info" }
}

/// The level word a line starts with, after any brackets and spaces: the
/// whole word, so "information" is none.
fn leading(line: &str) -> Option<&str> {
    let rest = line.trim_start_matches(['[', ' ', '\t', '\n', '\r', '\x0c']);
    let end = rest
        .find(|c: char| !(c.is_ascii_alphanumeric() || c == '_'))
        .unwrap_or(rest.len());
    let word = &rest[..end];
    LEADING
        .iter()
        .any(|l| l.eq_ignore_ascii_case(word))
        .then_some(word)
}

fn normalize(word: &str) -> Option<&'static str> {
    match word.trim().to_ascii_lowercase().as_str() {
        "debug" | "trace" => Some("debug"),
        "info" => Some("info"),
        "warn" | "warning" => Some("warn"),
        "error" | "err" | "fatal" | "panic" | "critical" => Some("error"),
        _ => None,
    }
}

/// Adds `object`'s fields to `out` in key order, so the cap keeps the same
/// keys every time. Numbers keep the text they were sent as.
fn flatten(out: &mut Attributes, prefix: &str, object: &BTreeMap<String, &RawValue>) {
    for (key, raw) in object {
        if out.len() >= MAX_ATTR_KEYS {
            return;
        }
        let name = clip(&format!("{prefix}{key}"), MAX_ATTR_VALUE).to_owned();
        let text = raw.get();
        let value = match text.as_bytes().first() {
            Some(b'{') => {
                if let Ok(nested) = serde_json::from_str::<BTreeMap<String, &RawValue>>(text) {
                    flatten(out, &format!("{name}."), &nested);
                }
                continue;
            }
            Some(b'"') => serde_json::from_str::<String>(text).unwrap_or_default(),
            // Arrays compact, objects in them with sorted keys.
            Some(b'[') => serde_json::from_str::<serde_json::Value>(text)
                .map_or_else(|_| String::new(), |v| v.to_string()),
            // null, true, false, and numbers as written.
            _ => text.to_owned(),
        };
        out.insert(name, clip(&value, MAX_ATTR_VALUE).to_owned());
    }
}

/// `s` cut to at most `n` bytes without splitting a character.
pub fn clip(s: &str, n: usize) -> &str {
    &s[..s.floor_char_boundary(n)]
}
