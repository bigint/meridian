use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use ts_rs::TS;
use uuid::Uuid;

use super::board::ServerBoard;
use super::common::StringMap;
use super::field::Field;
use super::history::{HistoryRange, HistoryWarning};

#[derive(Debug, Clone, Serialize, TS)]
#[expect(
    clippy::struct_excessive_bools,
    reason = "independent facts the page shows"
)]
pub struct ServerSummary {
    /// Any of control, builder and node.
    pub roles: Vec<String>,
    /// How many containers run on it, as its agent last reported.
    pub running: usize,
    /// Services Meridian didn't place there (stray board cells); 0 while it isn't reporting.
    pub stray: usize,
    pub id: Uuid,
    pub name: String,
    pub short_name: String,
    pub hostname: String,
    pub labels: StringMap,
    pub latitude: Option<f64>,
    pub longitude: Option<f64>,
    pub agent_version: Option<String>,
    pub interval_seconds: Option<i64>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[ts(as = "Option<String>")]
    pub last_seen_at: Option<OffsetDateTime>,
    pub reporting: bool,
    pub stale: bool,
    /// A node, not deleted: services' copies are placed on these, by region.
    pub live_node: bool,
    /// Takes public traffic: runs the world tunnel's connector when the connector limit allows, and gets the public routes.
    pub edge: bool,
    /// How many builds it runs at once, when a builder.
    pub build_concurrency: i32,
    /// A code from the region list; null until one is set.
    pub region: Option<String>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct ServerList {
    pub servers: Vec<ServerSummary>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct PlacementInfo {
    pub container_id: String,
    /// From the meridian.deployment label; null when the container has none.
    pub deployment_id: Option<Uuid>,
    pub id: Uuid,
    pub service_id: Option<Uuid>,
    pub name: String,
    /// A service's container (app), or one of Meridian's own.
    pub kind: String,
    /// The service name its labels give.
    pub service: Option<String>,
    pub image: Option<String>,
    pub version: Option<String>,
    pub state: Option<String>,
    pub health: Option<String>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[ts(as = "Option<String>")]
    pub started_at: Option<OffsetDateTime>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct ServerDetail {
    #[serde(flatten)]
    pub server: ServerSummary,
    pub board: ServerBoard,
    /// Null for a server that runs alone.
    pub private_address: Option<String>,
    /// Such as 10.0.8.0/22 on a node; null otherwise.
    pub subnet: Option<String>,
    /// Log shipping to history, as its agent last reported; null before.
    pub log_shipping: Option<LogShipping>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, TS)]
#[serde(rename_all = "lowercase")]
pub enum HeaviestBy {
    Cpu,
    Memory,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct ServerHeaviestParams {
    #[serde(default)]
    #[ts(optional = nullable)]
    pub range: HistoryRange,
    pub by: HeaviestBy,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct HeavyContainer {
    #[serde(flatten)]
    pub placement: PlacementInfo,
    /// Cores busy, averaged over the range; null when it wasn't measured then.
    pub cpu_cores: Option<f64>,
    /// Bytes, averaged over the range; null when it wasn't measured then.
    pub mem_used: Option<i64>,
}

/// A server's unhealthy containers, then its heaviest running ones.
#[derive(Debug, Clone, Serialize, TS)]
pub struct ServerHeaviest {
    pub rows: Vec<HeavyContainer>,
    pub warnings: Vec<HistoryWarning>,
}

// A blank error is null.
#[derive(Debug, Clone, Serialize, TS)]
pub struct LogShipping {
    #[serde(with = "time::serde::rfc3339::option")]
    #[ts(as = "Option<String>")]
    pub last_batch_at: Option<OffsetDateTime>,
    pub rows_dropped_1h: i64,
    pub last_error: Option<String>,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct EdgeRequest {
    pub edge: bool,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct RegionInfo {
    pub code: String,
    pub name: String,
    pub city: String,
    /// The ISO country code.
    pub country: String,
    /// Servers in it that are alive: a server silent 5 minutes is not.
    pub live_servers: usize,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct RegionRequest {
    pub region: String,
}

#[derive(Debug, Clone, Deserialize, TS)]
pub struct BuildsRequest {
    /// 1 or more.
    pub build_concurrency: i32,
}

/// Both keys are required, so a missing key is a 422; null takes the server off the map.
#[derive(Debug, Clone, Deserialize, TS)]
pub struct LocationRequest {
    #[serde(default)]
    #[ts(as = "Option<f64>")]
    pub latitude: Field<f64>,
    #[serde(default)]
    #[ts(as = "Option<f64>")]
    pub longitude: Field<f64>,
}
