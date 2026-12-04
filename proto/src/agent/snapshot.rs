//! `POST /agent/snapshots`: what the agent sees on its server, sent every
//! interval. Meridian answers 202 with a [`SnapshotAnswer`], 422 or 400 with
//! `{"errors": ["…"]}` for a snapshot it refuses, and 429 with
//! `Retry-After` when the agent should slow down.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};

use super::telemetry::{SourceHealth, Table};
use crate::json::null_as_default;

/// Where the agent posts its snapshots.
pub const SNAPSHOTS_PATH: &str = "/agent/snapshots";

/// The largest snapshot Meridian takes. An agent drops containers from the
/// end until its snapshot fits, and says so with [`Snapshot::truncated`].
pub const MAX_SNAPSHOT_BYTES: usize = 1 << 20;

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
    #[serde(deserialize_with = "null_as_default")]
    pub labels: BTreeMap<String, String>,
    /// Meridian's containers on the server, by name.
    #[serde(deserialize_with = "null_as_default")]
    pub containers: Vec<Container>,
    /// Containers were dropped to fit [`MAX_SNAPSHOT_BYTES`].
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub truncated: bool,
    /// Each telemetry table's health, while the agent collects.
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub collect: BTreeMap<Table, SourceHealth>,
}

/// One of Meridian's containers, as Docker inspects it.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Container {
    /// The full container id.
    pub id: String,
    pub name: String,
    /// The image the container was created from, as configured.
    pub image: String,
    /// Its `service` label: the app, `svc-<id>`; empty for the proxy.
    pub service: String,
    /// Its `role` label; empty for the proxy.
    pub role: String,
    /// What its name has after `<service>-<role>-`; empty for the proxy.
    pub version: String,
    pub kind: ContainerKind,
    /// Docker's state: `running`, `exited` and so on.
    pub state: String,
    /// Docker's health status; empty without a health check.
    pub health: String,
    /// When it last started, as Docker wrote it (RFC 3339); empty when it
    /// never has.
    pub started_at: String,
    /// Its `meridian.deployment` label; 0 without one.
    #[serde(default, skip_serializing_if = "is_zero")]
    pub deployment: i64,
}

/// What a container is to Meridian.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum ContainerKind {
    /// A service's container, named and labelled by Kaji.
    App,
    /// Torii.
    Proxy,
}

/// Meridian's answer to a snapshot it took.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct SnapshotAnswer {
    /// Whether the agent should collect telemetry: whether Meridian's history
    /// is connected.
    #[serde(default)]
    pub collect: bool,
}

#[expect(
    clippy::trivially_copy_pass_by_ref,
    reason = "serde's skip_serializing_if passes a reference"
)]
fn is_zero(value: &i64) -> bool {
    *value == 0
}
