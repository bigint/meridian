//! `POST /agent/snapshots`: what the agent sees on its server, sent every
//! interval. Meridian answers 202 when it took it, 422 or 400 with
//! `{"errors": ["…"]}` for a snapshot it refuses, and 429 with
//! `Retry-After` when the agent should slow down.

use std::collections::BTreeMap;
use std::time::Duration;
use uuid::Uuid;

use serde::{Deserialize, Serialize};

use super::telemetry::{SourceHealth, Table};

/// Where the agent posts its snapshots.
pub const SNAPSHOTS_PATH: &str = "/agent/snapshots";

/// The largest snapshot Meridian takes. An agent drops containers from the
/// end until its snapshot fits, and says so with [`Snapshot::truncated`].
pub const MAX_SNAPSHOT_BYTES: usize = 1 << 20;

/// How often an agent snapshots.
pub const DEFAULT_INTERVAL: Duration = Duration::from_secs(15);

/// The longest interval Meridian takes from a snapshot: past a day the
/// server shows as down long before it reports.
pub const MAX_INTERVAL: Duration = Duration::from_hours(24);

/// The most containers Meridian keeps from one snapshot.
pub const MAX_CONTAINERS: usize = 2000;

/// What the agent sees on its server at one moment.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Snapshot {
    pub agent_version: String,
    /// The host's `/etc/machine-id`: which server this is.
    pub machine_id: String,
    pub hostname: String,
    /// The configured interval in whole seconds, before jitter, so Meridian
    /// knows how long a silence means the agent is gone.
    pub interval_seconds: u64,
    /// `MERIDIAN_LABELS`, such as `region=sgp`.
    pub labels: BTreeMap<String, String>,
    /// Meridian's containers on the server, by name.
    pub containers: Vec<Container>,
    /// Containers were dropped to fit [`MAX_SNAPSHOT_BYTES`].
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub truncated: bool,
    /// Each telemetry table's health, while the agent collects.
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub collect: BTreeMap<Table, SourceHealth>,
    /// The host's memory, which placement reads; none when it can't be
    /// read.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub host: Option<HostMemory>,
}

/// The host's memory, in bytes.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub struct HostMemory {
    /// `MemTotal - MemAvailable`.
    pub memory_used: u64,
    pub memory_total: u64,
}

/// One of Meridian's containers, as Docker inspects it.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Container {
    /// The full container id.
    pub id: String,
    pub name: String,
    /// The image the container was created from, as configured.
    pub image: String,
    /// Its `service` label: the app, `svc-<id>`; none for the proxy.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub service: Option<String>,
    /// Its `meridian.version` label: the image tag it was made from; none
    /// for the proxy.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub version: Option<String>,
    pub kind: ContainerKind,
    /// Docker's state: `running`, `exited` and so on.
    pub state: String,
    /// Docker's health status; none without a health check.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub health: Option<String>,
    /// When it last started, as Docker wrote it (RFC 3339); none when it
    /// never has.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub started_at: Option<String>,
    /// Its `meridian.deployment` label, when it has one.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub deployment: Option<Uuid>,
}

/// What a container is to Meridian.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum ContainerKind {
    /// A service's container, named and labelled by meridian-node.
    App,
    /// The proxy.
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
