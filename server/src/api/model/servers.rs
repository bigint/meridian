use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::ToSchema;
use uuid::Uuid;

use super::board::ServerBoard;
use super::common::StringMap;
use super::field::Field;

#[derive(Debug, Clone, Serialize, ToSchema)]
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
    #[schema(required)]
    pub latitude: Option<f64>,
    #[schema(required)]
    pub longitude: Option<f64>,
    #[schema(required)]
    pub agent_version: Option<String>,
    #[schema(required)]
    pub interval_seconds: Option<i64>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub last_seen_at: Option<OffsetDateTime>,
    pub reporting: bool,
    pub stale: bool,
    /// A node, not deleted: a service's nodes are chosen among these.
    pub live_node: bool,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ServerList {
    pub servers: Vec<ServerSummary>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct PlacementInfo {
    pub container_id: String,
    /// From the meridian.deployment label; null when the container has none.
    #[schema(required)]
    pub deployment_id: Option<Uuid>,
    pub id: Uuid,
    #[schema(required)]
    pub service_id: Option<Uuid>,
    pub name: String,
    /// A service's container (app), or one of Meridian's own.
    pub kind: String,
    /// The service name its labels give.
    #[schema(required)]
    pub service: Option<String>,
    #[schema(required)]
    pub image: Option<String>,
    #[schema(required)]
    pub version: Option<String>,
    #[schema(required)]
    pub state: Option<String>,
    #[schema(required)]
    pub health: Option<String>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub started_at: Option<OffsetDateTime>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ServerDetail {
    #[serde(flatten)]
    pub server: ServerSummary,
    pub placements: Vec<PlacementInfo>,
    pub board: ServerBoard,
    /// Its MagicDNS name, where other servers reach it; null until said.
    #[schema(required)]
    pub tailnet_name: Option<String>,
    /// Its tailnet IPv4 address; null until reported.
    #[schema(required)]
    pub tailnet_ip: Option<String>,
    /// Such as 10.0.8.0/22 on a node; null otherwise.
    #[schema(required)]
    pub subnet: Option<String>,
    /// Log shipping to history, as its agent last reported; null before.
    #[schema(required)]
    pub log_shipping: Option<LogShipping>,
}

// A blank error is null.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct LogShipping {
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub last_batch_at: Option<OffsetDateTime>,
    pub rows_dropped_1h: i64,
    #[schema(required)]
    pub last_error: Option<String>,
}

/// Both keys are required, so a missing key is a 422; null takes the server off the map.
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct LocationRequest {
    #[serde(default)]
    #[schema(value_type = Option<f64>, required)]
    pub latitude: Field<f64>,
    #[serde(default)]
    #[schema(value_type = Option<f64>, required)]
    pub longitude: Field<f64>,
}
