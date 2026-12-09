use serde::{Deserialize, Serialize};

pub const MAX_MESSAGE_BYTES: usize = 8192;
pub const ELLIPSIS: &str = "…";
pub const MAX_LIVE_CONTAINERS: usize = 500;
pub const MAX_BATCH_LINES: usize = 1000;
pub const BACKLOG: u32 = 200;

/// One live frame, as the sampler and tails make it; on the wire it is a [`FromNode`].
///
/// [`FromNode`]: crate::node::control::FromNode
#[derive(Debug, Clone, PartialEq)]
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
