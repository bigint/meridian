use std::collections::BTreeMap;
use std::time::Duration;
use uuid::Uuid;

use serde::{Deserialize, Serialize};

use super::telemetry::{SourceHealth, Table};

pub const SNAPSHOTS_PATH: &str = "/agent/snapshots";

/// An agent drops containers from the end until it fits, and sets `truncated`.
pub const MAX_SNAPSHOT_BYTES: usize = 1 << 20;

pub const DEFAULT_INTERVAL: Duration = Duration::from_secs(15);

/// Past a day the server shows as down long before it reports.
pub const MAX_INTERVAL: Duration = Duration::from_hours(24);

pub const MAX_CONTAINERS: usize = 2000;

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Snapshot {
    pub agent_version: String,
    pub machine_id: String,
    pub hostname: String,
    /// Before jitter, so Meridian knows how long a silence means the agent is gone.
    pub interval_seconds: u64,
    pub labels: BTreeMap<String, String>,
    pub containers: Vec<Container>,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub truncated: bool,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub collect: BTreeMap<Table, SourceHealth>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub host: Option<HostMemory>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub struct HostMemory {
    /// `MemTotal - MemAvailable`.
    pub memory_used: u64,
    pub memory_total: u64,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Container {
    pub id: String,
    pub name: String,
    pub image: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub service: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub version: Option<String>,
    pub kind: ContainerKind,
    pub state: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub health: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub started_at: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub deployment: Option<Uuid>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum ContainerKind {
    App,
    Proxy,
}

impl ContainerKind {
    pub fn as_str(self) -> &'static str {
        match self {
            Self::App => "app",
            Self::Proxy => "proxy",
        }
    }
}

impl TryFrom<String> for ContainerKind {
    type Error = crate::UnknownWord;

    fn try_from(word: String) -> Result<Self, Self::Error> {
        [Self::App, Self::Proxy]
            .into_iter()
            .find(|kind| kind.as_str() == word)
            .ok_or(crate::UnknownWord {
                kind: "container kind",
                word,
            })
    }
}
