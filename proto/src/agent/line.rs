use std::time::Duration;

use serde::{Deserialize, Serialize};

pub const LINE_PATH: &str = "/agent/live";
pub const LINE_PROTOCOL: &str = "meridian-agent.v1";
pub const PING_INTERVAL: Duration = Duration::from_secs(3);
pub const MAX_FRAME_BYTES: usize = 4 << 20;

pub const MAX_MESSAGE_BYTES: usize = 8192;
pub const ELLIPSIS: &str = "…";
pub const MAX_LIVE_CONTAINERS: usize = 500;
pub const MAX_BATCH_LINES: usize = 1000;
pub const BACKLOG: u32 = 200;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "type", rename = "hello", from = "HelloMessage")]
pub struct Hello {
    pub machine_id: String,
}

/// A struct's serde tag is only written, so this enum checks `type` is `hello` on read.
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

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "lowercase")]
pub enum ServerMessage {
    Ready,
    /// Unknown server: its next snapshot registers it, so retry soon.
    Rejected,
    /// Bad token: the agent backs off a long time.
    Refused,
    Ping,
    Watch {
        seconds: u32,
    },
    Tail {
        container: String,
        seconds: u32,
        backlog: u32,
    },
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
#[serde(tag = "action", rename_all = "lowercase")]
pub enum AgentFrame {
    Stats(StatsFrame),
    Logs(LogsFrame),
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct StatsFrame {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub host: Option<HostStats>,
    pub containers: Vec<ContainerStats>,
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct HostStats {
    pub cpu_cores: f64,
    pub cores: u32,
    pub memory_used: u64,
    pub memory_total: u64,
    pub load1: f64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub disk_used: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub disk_total: Option<u64>,
}

/// Rates are bytes a second.
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize)]
pub struct ContainerStats {
    pub id: String,
    pub cpu_cores: f64,
    pub memory_used: u64,
    pub memory_limit: u64,
    pub net_rx: f64,
    pub net_tx: f64,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(untagged)]
pub enum LogsFrame {
    // A batch has every field a reply has, so it is tried first.
    Batch(LogBatch),
    Reply(LogReply),
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct LogBatch {
    pub container: String,
    pub backlog: bool,
    pub lines: Vec<LogLine>,
    pub dropped: u64,
    pub ended: bool,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct LogReply {
    pub container: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub refused: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct LogLine {
    pub t: String,
    pub s: LineStream,
    pub m: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum LineStream {
    Out,
    Err,
}
