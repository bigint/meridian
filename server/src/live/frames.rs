//! The boundary for what agents send, and the messages the hub sends.
//!
//! Agents' frames arrive as `meridian-proto`'s types; what pages get of them
//! is held to the contract here, value by value: a container id, line or
//! number that breaks it drops itself rather than the frame. What goes to
//! pages is written with its keys sorted.

use axum::extract::ws::Utf8Bytes;
use meridian_proto::agent::line::{
    self as wire, LineStream, LogsFrame, MAX_BATCH_LINES, MAX_LIVE_CONTAINERS, MAX_MESSAGE_BYTES,
    ServerMessage, StatsFrame,
};
use serde::Serialize;
use utoipa::ToSchema;
use utoipa::openapi::schema::{Object, ObjectBuilder, Type};

/// The longest timestamp a log line may carry, in characters.
const MAX_TIME: usize = 40;
/// The longest message, in characters: the agent cuts at
/// [`MAX_MESSAGE_BYTES`] bytes and adds an ellipsis.
const MAX_MESSAGE: usize = MAX_MESSAGE_BYTES + 1;
/// The longest reason a tail may be refused with.
const MAX_REASON: usize = 80;

/// A full container id: 12 to 64 lowercase hex digits.
pub fn is_container_id(id: &str) -> bool {
    (12..=64).contains(&id.len()) && id.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
}

/// A host's figures in a stats frame; each is left out when the agent sent
/// no good number for it.
#[derive(Debug, Serialize, ToSchema)]
#[schema(as = LiveHost)]
pub struct Host {
    /// Cores busy
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    cpu_cores: Option<f64>,
    /// Cores the host has
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    cores: Option<f64>,
    /// Bytes
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    disk_total: Option<f64>,
    /// Bytes
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    disk_used: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    load1: Option<f64>,
    /// Bytes
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    memory_total: Option<f64>,
    /// Bytes
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    memory_used: Option<f64>,
}

/// One container's figures in a stats frame; each is left out when the
/// agent sent no good number for it. Rates are bytes a second.
#[derive(Debug, Serialize, ToSchema)]
#[schema(as = LiveContainerStats)]
pub struct ContainerStats {
    /// Cores busy
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    cpu_cores: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    disk_read: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    disk_write: Option<f64>,
    /// The container's full id
    id: String,
    /// Bytes
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    memory_limit: Option<f64>,
    /// Bytes
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    memory_used: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    net_rx: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    net_tx: Option<f64>,
}

/// The data of a `stats` frame: a server's host and its running
/// containers, as its agent last sampled them.
#[derive(Debug, Serialize, ToSchema)]
#[schema(as = LiveStats)]
pub struct Stats {
    containers: Vec<ContainerStats>,
    /// Left out until the agent has two samples of the host to compare
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(nullable = false)]
    host: Option<Host>,
}

/// Reads a stats frame. At most [`MAX_LIVE_CONTAINERS`] containers, each
/// with a full id.
pub fn parse_stats(frame: StatsFrame) -> Stats {
    let containers = frame
        .containers
        .into_iter()
        .filter(|container| is_container_id(&container.id))
        .take(MAX_LIVE_CONTAINERS)
        .map(|container| ContainerStats {
            cpu_cores: number(container.cpu_cores),
            disk_read: number(container.disk_read),
            disk_write: number(container.disk_write),
            id: container.id,
            memory_limit: Some(bytes(container.memory_limit)),
            memory_used: Some(bytes(container.memory_used)),
            net_rx: number(container.net_rx),
            net_tx: number(container.net_tx),
        })
        .collect();
    let host = frame.host.map(|host| Host {
        cpu_cores: number(host.cpu_cores),
        cores: Some(f64::from(host.cores)),
        disk_total: host.disk_total.map(bytes),
        disk_used: host.disk_used.map(bytes),
        load1: number(host.load1),
        memory_total: Some(bytes(host.memory_total)),
        memory_used: Some(bytes(host.memory_used)),
    });
    Stats { containers, host }
}

/// `n`, when it is a finite number of zero or more.
fn number(n: f64) -> Option<f64> {
    (n.is_finite() && n >= 0.0).then_some(n)
}

/// A byte count as pages read every figure: a JSON float.
#[expect(
    clippy::cast_precision_loss,
    reason = "byte counts are far below 2^53, where f64 stops being exact"
)]
fn bytes(n: u64) -> f64 {
    n as f64
}

/// One log line
#[derive(Clone, Debug, Serialize, ToSchema)]
#[schema(as = LiveLine)]
pub struct Line {
    /// Docker's RFC 3339 timestamp, as Docker wrote it
    pub t: String,
    #[schema(schema_with = line_stream)]
    pub s: LineStream,
    pub m: String,
}

/// `LineStream`'s schema, which the proto crate doesn't derive.
fn line_stream() -> Object {
    ObjectBuilder::new()
        .schema_type(Type::String)
        .description(Some("Which stream a line came from"))
        .enum_values(Some(["out", "err"]))
        .build()
}

// A log batch after the boundary.
/// A batch of one container's log lines, with what its tail says
#[derive(Clone, Debug, Default, Serialize, ToSchema)]
#[schema(as = LogBatch)]
pub struct Batch {
    /// The container's full id
    pub container: String,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub lines: Vec<Line>,
    /// The lines are from before the page asked: what the agent kept
    #[serde(skip_serializing_if = "is_false")]
    pub backlog: bool,
    /// Lines the agent dropped since the last batch
    #[serde(skip_serializing_if = "is_zero")]
    #[schema(value_type = isize)]
    pub dropped: u64,
    /// The container stopped
    #[serde(skip_serializing_if = "is_false")]
    pub ended: bool,
    /// The agent stopped tailing it
    #[serde(skip_serializing_if = "is_false")]
    pub off: bool,
    /// Why the agent won't tail it
    #[serde(skip_serializing_if = "String::is_empty")]
    pub refused: String,
}

/// The data of a `logs` or `traffic` frame: a batch from one container and
/// the placement it came from. A traffic batch carries only request lines,
/// and never a backlog.
#[derive(Serialize, ToSchema)]
#[schema(as = LiveBatch)]
pub struct Sourced<'a> {
    #[serde(flatten)]
    #[schema(value_type = Batch)]
    pub batch: &'a Batch,
    /// The placement's id
    pub source: i64,
}

impl Batch {
    /// Whether the batch says anything about its tail besides lines.
    pub fn has_status(&self) -> bool {
        self.dropped > 0 || self.ended || self.off || !self.refused.is_empty()
    }
}

/// Reads a logs frame: lines that break the contract are dropped one by
/// one, and a batch that says nothing is no batch.
pub fn parse_logs(frame: LogsFrame) -> Option<Batch> {
    let batch = match frame {
        LogsFrame::Batch(sent) => Batch {
            lines: sent
                .lines
                .into_iter()
                .take(MAX_BATCH_LINES)
                .filter_map(line)
                .collect(),
            container: sent.container,
            backlog: sent.backlog,
            dropped: sent.dropped,
            ended: sent.ended,
            ..Batch::default()
        },
        LogsFrame::Reply(reply) => Batch {
            container: reply.container,
            off: reply.off,
            refused: Some(reply.refused)
                .filter(|r| r.chars().count() <= MAX_REASON)
                .unwrap_or_default(),
            ..Batch::default()
        },
    };
    (is_container_id(&batch.container) && (!batch.lines.is_empty() || batch.has_status()))
        .then_some(batch)
}

fn line(sent: wire::LogLine) -> Option<Line> {
    (sent.t.chars().count() <= MAX_TIME && sent.m.chars().count() <= MAX_MESSAGE).then_some(Line {
        t: sent.t,
        s: sent.s,
        m: sent.m,
    })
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

/// A message to a page: `{"data": …, "type": …}`, keys sorted.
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
    match serde_json::to_string(value) {
        Ok(text) => Utf8Bytes::from(text),
        // Every message here is structs, strings and numbers, which always
        // serialize; an empty object is sent should that ever change.
        Err(err) => {
            tracing::error!(error = %err, "live: encode a message");
            Utf8Bytes::from_static("{}")
        }
    }
}
