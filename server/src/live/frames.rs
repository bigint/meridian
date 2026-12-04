//! The boundary for what agents send, and the messages the hub sends.
//!
//! Agents in the field are parsed leniently, as `meridian-proto` warns: a
//! frame is read as loose JSON, and only what the contract allows comes out,
//! value by value, so one bad line or number drops itself rather than the
//! frame. What goes to pages is written as Go wrote it (keys sorted, Go's
//! number forms), because the frontend was written against those bytes.

use std::collections::BTreeMap;

use axum::extract::ws::Utf8Bytes;
use meridian_proto::agent::line::{
    LineStream, MAX_BATCH_LINES, MAX_LIVE_CONTAINERS, MAX_MESSAGE_BYTES, ServerMessage,
};
use serde::Serialize;
use serde_json::{Map, Value};

/// The longest timestamp a log line may carry, in characters.
const MAX_TIME: usize = 40;
/// The longest message, in characters: the agent cuts at
/// [`MAX_MESSAGE_BYTES`] bytes and adds an ellipsis.
const MAX_MESSAGE: usize = MAX_MESSAGE_BYTES + 1;
/// The longest reason a tail may be refused with.
const MAX_REASON: usize = 80;

const HOST_KEYS: [&str; 7] = [
    "cpu_cores",
    "cores",
    "memory_used",
    "memory_total",
    "load1",
    "disk_used",
    "disk_total",
];
const CONTAINER_KEYS: [&str; 7] = [
    "cpu_cores",
    "memory_used",
    "memory_limit",
    "net_rx",
    "net_tx",
    "disk_read",
    "disk_write",
];

/// A full container id: 12 to 64 lowercase hex digits.
pub fn is_container_id(id: &str) -> bool {
    (12..=64).contains(&id.len()) && id.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
}

/// A stats frame after the boundary: only the contract's keys, as finite
/// numbers of zero or more.
#[derive(Debug, Serialize)]
pub struct Stats {
    containers: Vec<BTreeMap<&'static str, Value>>,
    #[serde(skip_serializing_if = "Option::is_none")]
    host: Option<BTreeMap<&'static str, f64>>,
}

/// Reads a stats frame. At most [`MAX_LIVE_CONTAINERS`] containers, each
/// with a full id; a host with no good number is left out.
pub fn parse_stats(frame: &Map<String, Value>) -> Stats {
    let containers = frame
        .get("containers")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .filter_map(|raw| {
            let container = raw.as_object()?;
            let id = container
                .get("id")?
                .as_str()
                .filter(|id| is_container_id(id))?;
            let mut entry: BTreeMap<&'static str, Value> = numbers(container, &CONTAINER_KEYS)
                .into_iter()
                .map(|(k, v)| (k, Value::from(v)))
                .collect();
            entry.insert("id", Value::from(id));
            Some(entry)
        })
        .take(MAX_LIVE_CONTAINERS)
        .collect();
    let host = frame
        .get("host")
        .and_then(Value::as_object)
        .map(|host| numbers(host, &HOST_KEYS))
        .filter(|host| !host.is_empty());
    Stats { containers, host }
}

/// The `keys` whose values are finite numbers of zero or more (`null`
/// reads as zero).
fn numbers(object: &Map<String, Value>, keys: &[&'static str]) -> BTreeMap<&'static str, f64> {
    keys.iter()
        .filter_map(|key| {
            // Go's decoder leaves a number it reads `null` into at zero.
            let n = match object.get(*key)? {
                Value::Null => 0.0,
                value => value.as_f64()?,
            };
            (n.is_finite() && n >= 0.0).then_some((*key, n))
        })
        .collect()
}

/// One log line as the contract has it.
#[derive(Clone, Debug, Serialize)]
pub struct Line {
    pub t: String,
    pub s: LineStream,
    pub m: String,
}

/// A log batch after the boundary.
#[derive(Clone, Debug, Default, Serialize)]
pub struct Batch {
    pub container: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub lines: Vec<Line>,
    #[serde(skip_serializing_if = "is_false")]
    pub backlog: bool,
    #[serde(skip_serializing_if = "is_zero")]
    pub dropped: u64,
    #[serde(skip_serializing_if = "is_false")]
    pub ended: bool,
    #[serde(skip_serializing_if = "is_false")]
    pub off: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub refused: String,
}

impl Batch {
    /// Whether the batch says anything about its tail besides lines.
    pub fn has_status(&self) -> bool {
        self.dropped > 0 || self.ended || self.off || !self.refused.is_empty()
    }
}

/// Reads a logs frame: lines that break the contract are dropped one by
/// one, and a batch that says nothing is no batch.
pub fn parse_logs(frame: &Map<String, Value>) -> Option<Batch> {
    let container = frame
        .get("container")?
        .as_str()
        .filter(|id| is_container_id(id))?;
    let lines = frame
        .get("lines")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .take(MAX_BATCH_LINES)
        .filter_map(line)
        .collect();
    let flag = |key: &str| frame.get(key) == Some(&Value::Bool(true));
    let batch = Batch {
        container: container.to_owned(),
        lines,
        backlog: flag("backlog"),
        dropped: frame.get("dropped").and_then(count).unwrap_or(0),
        ended: flag("ended"),
        off: flag("off"),
        refused: frame
            .get("refused")
            .and_then(Value::as_str)
            .filter(|r| !r.is_empty() && r.chars().count() <= MAX_REASON)
            .unwrap_or_default()
            .to_owned(),
    };
    (!batch.lines.is_empty() || batch.has_status()).then_some(batch)
}

fn line(raw: &Value) -> Option<Line> {
    let line = raw.as_object()?;
    let s = match line.get("s")?.as_str()? {
        "out" => LineStream::Out,
        "err" => LineStream::Err,
        _ => return None,
    };
    let t = string(line.get("t")?).filter(|t| t.chars().count() <= MAX_TIME)?;
    let m = string(line.get("m")?).filter(|m| m.chars().count() <= MAX_MESSAGE)?;
    Some(Line {
        t: t.to_owned(),
        s,
        m: m.to_owned(),
    })
}

/// A string, with `null` read as empty, as Go's decoder reads it.
fn string(value: &Value) -> Option<&str> {
    match value {
        Value::String(s) => Some(s),
        Value::Null => Some(""),
        _ => None,
    }
}

/// A whole count above zero, written as an integer or as a float with no
/// fraction.
fn count(value: &Value) -> Option<u64> {
    if let Some(n) = value.as_u64() {
        return (n > 0).then_some(n);
    }
    let f = value.as_f64()?;
    #[expect(
        clippy::cast_possible_truncation,
        clippy::cast_sign_loss,
        clippy::cast_precision_loss,
        reason = "f is a whole number above zero, checked against u64's range first"
    )]
    (f > 0.0 && f.fract() == 0.0 && f < u64::MAX as f64).then_some(f as u64)
}

#[expect(
    clippy::trivially_copy_pass_by_ref,
    reason = "serde's skip_serializing_if passes a reference"
)]
fn is_false(value: &bool) -> bool {
    !*value
}

#[expect(
    clippy::trivially_copy_pass_by_ref,
    reason = "serde's skip_serializing_if passes a reference"
)]
fn is_zero(value: &u64) -> bool {
    *value == 0
}

/// A message to a page: `{"data": …, "type": …}`, the keys in the order Go
/// wrote them.
#[derive(Serialize)]
struct ToPage<'a, T> {
    #[serde(skip_serializing_if = "Option::is_none")]
    data: Option<T>,
    #[serde(rename = "type")]
    kind: &'a str,
}

/// A page message of `kind` carrying `data`.
pub fn to_page<T: Serialize>(kind: &str, data: T) -> Utf8Bytes {
    encode(&ToPage {
        data: Some(data),
        kind,
    })
}

/// The first message on every page stream: it was taken.
pub fn confirm() -> Utf8Bytes {
    encode(&ToPage::<()> {
        data: None,
        kind: "confirm",
    })
}

/// A message down an agent's line.
pub fn to_agent(message: &ServerMessage) -> Utf8Bytes {
    encode(message)
}

fn encode<T: Serialize>(value: &T) -> Utf8Bytes {
    match meridian_proto::json::to_string(value) {
        Ok(text) => Utf8Bytes::from(text),
        // Every message here is structs, strings and numbers, which always
        // serialize; an empty object is sent should that ever change.
        Err(err) => {
            tracing::error!(error = %err, "live: encode a message");
            Utf8Bytes::from_static("{}")
        }
    }
}
