//! `GET /agent/live`: the agent's one WebSocket into Meridian, subprotocol
//! [`LINE_PROTOCOL`], JSON text messages both ways.
//!
//! The agent opens with a [`Hello`]; Meridian answers
//! [`ServerMessage::Ready`], or [`ServerMessage::Rejected`] for a server it
//! doesn't know yet. From then on Meridian sends pings every
//! [`PING_INTERVAL`] and leases: [`ServerMessage::Watch`] asks for stats a
//! second, [`ServerMessage::Tail`] for one container's logs, each for
//! `seconds` and renewed while somebody still looks. The agent answers with
//! [`AgentFrame`]s. [`ServerMessage::Refused`] means the token is no good:
//! the agent backs off long before it tries again.

use std::time::Duration;

use serde::{Deserialize, Serialize};

/// Where the agent opens its line.
pub const LINE_PATH: &str = "/agent/live";
/// The WebSocket subprotocol both ends ask for.
pub const LINE_PROTOCOL: &str = "meridian-agent.v1";
/// How often Meridian pings an agent's line.
pub const PING_INTERVAL: Duration = Duration::from_secs(3);
/// The largest message Meridian reads from an agent.
pub const MAX_FRAME_BYTES: usize = 4 << 20;

/// The most of a log line's message the agent keeps, in bytes; it cuts
/// between characters and adds [`ELLIPSIS`].
pub const MAX_MESSAGE_BYTES: usize = 8192;
/// What ends a cut message.
pub const ELLIPSIS: &str = "…";
/// The most containers a stats frame carries; Meridian ignores the rest.
pub const MAX_LIVE_CONTAINERS: usize = 500;
/// The most lines Meridian reads from one log batch.
pub const MAX_BATCH_LINES: usize = 1000;
/// How many past lines Meridian asks a container for when someone starts
/// reading its logs.
pub const BACKLOG: u32 = 200;

/// The agent's first message: which server it runs on. Reading one checks
/// its `type` is `hello`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "type", rename = "hello", from = "HelloMessage")]
pub struct Hello {
    /// The host's `/etc/machine-id`, as its snapshots carry it.
    pub machine_id: String,
}

/// [`Hello`] as read: a tag on a struct is only written, so the check that
/// it says `hello` is this enum's.
#[derive(Deserialize)]
#[serde(tag = "type", rename_all = "lowercase")]
enum HelloMessage {
    Hello { machine_id: String },
}

impl From<HelloMessage> for Hello {
    fn from(message: HelloMessage) -> Self {
        let HelloMessage::Hello { machine_id } = message;
        Self { machine_id }
    }
}

/// What Meridian sends down the line.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "lowercase")]
pub enum ServerMessage {
    /// The hello is taken: the agent may send frames.
    Ready,
    /// Meridian doesn't know this server yet; its next snapshot registers
    /// it, so the agent tries again soon.
    Rejected,
    /// The token is no good, or Meridian wants this agent gone.
    Refused,
    /// Keeps the line alive; the agent need not answer.
    Ping,
    /// Send stats frames for the next `seconds`.
    Watch { seconds: u32 },
    /// Send `container`'s logs for the next `seconds`, starting with up to
    /// `backlog` past lines when the tail is new.
    Tail {
        container: String,
        seconds: u32,
        backlog: u32,
    },
}

/// What the agent sends up the line once Meridian is ready.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(tag = "action", rename_all = "lowercase")]
pub enum AgentFrame {
    /// A second's stats, while a watch lasts.
    Stats(StatsFrame),
    /// A tail's logs, or the answer to one.
    Logs(LogsFrame),
}

/// One second's stats of the host and its Meridian containers.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct StatsFrame {
    /// The host; none until the agent has two samples to compare.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub host: Option<HostStats>,
    /// The running containers that have a fresh sample, at most
    /// [`MAX_LIVE_CONTAINERS`].
    pub containers: Vec<ContainerStats>,
}

/// The host's numbers in a stats frame.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct HostStats {
    /// CPU in use, in cores.
    pub cpu_cores: f64,
    pub cores: u32,
    pub memory_used: u64,
    pub memory_total: u64,
    pub load1: f64,
    /// Bytes used on the host's disk; none when unknown.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub disk_used: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub disk_total: Option<u64>,
}

/// One container's numbers in a stats frame. Rates are bytes a second.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct ContainerStats {
    /// The full container id.
    pub id: String,
    pub cpu_cores: f64,
    pub memory_used: u64,
    pub memory_limit: u64,
    pub net_rx: f64,
    pub net_tx: f64,
    pub disk_read: f64,
    pub disk_write: f64,
}

/// A `logs` frame: lines, or the answer to a tail the agent won't or can't
/// serve.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(untagged)]
pub enum LogsFrame {
    // A batch has every field a reply has, so it is tried first.
    Batch(LogBatch),
    Reply(LogReply),
}

/// Lines from one container's tail.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct LogBatch {
    /// The full container id.
    pub container: String,
    /// These lines are from before the tail started.
    pub backlog: bool,
    pub lines: Vec<LogLine>,
    /// Lines dropped since the last batch, because Meridian read slower than
    /// the container wrote.
    pub dropped: u64,
    /// The container's log ended: it stopped, or its tail did.
    pub ended: bool,
}

/// The agent's answer to a tail it won't serve.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct LogReply {
    pub container: String,
    /// Log tailing is off on this agent.
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub off: bool,
    /// Why the agent won't tail this container: too many tailed already,
    /// no such container, or Docker failed.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub refused: String,
}

/// One log line.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct LogLine {
    /// Docker's RFC 3339 timestamp, as Docker wrote it.
    pub t: String,
    pub s: LineStream,
    /// The message: valid UTF-8, at most [`MAX_MESSAGE_BYTES`] and then an
    /// [`ELLIPSIS`].
    pub m: String,
}

/// Which stream a log line came from.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum LineStream {
    Out,
    Err,
}
