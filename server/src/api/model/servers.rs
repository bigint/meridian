//! Servers: the list, one server and what runs on it, and its place on the
//! map.

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::{IntoParams, ToSchema};
use uuid::Uuid;

use super::board::Board;
use super::common::StringMap;
use super::field::Field;

// Fields are in the contract's order, which puts the three it explains
// first.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ServerSummary {
    /// Any of control, builder and node.
    pub roles: Vec<String>,
    /// How many containers run on it, as its agent last reported.
    #[schema(value_type = isize)]
    pub running: usize,
    /// How many services run on it that Meridian didn't place there: its board cells in the stray state. 0 while it isn't reporting or has gone silent, as the board judges no cell stray there.
    #[schema(value_type = isize)]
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
    #[schema(value_type = Option<isize>, required)]
    pub interval_seconds: Option<i64>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub last_seen_at: Option<OffsetDateTime>,
    pub reporting: bool,
    pub stale: bool,
    /// Whether it can run services now: a node, not deleted. A project's nodes are chosen among these.
    pub live_node: bool,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct ServerList {
    pub servers: Vec<ServerSummary>,
}

// A container on a server, as its agent last reported it.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct PlacementInfo {
    pub container_id: String,
    /// The deployment it runs, from the meridian.deployment label meridian-node sets; null when the container has none or its agent doesn't send it.
    #[schema(required)]
    pub deployment_id: Option<Uuid>,
    pub id: Uuid,
    /// The Meridian service it runs, if any.
    #[schema(required)]
    pub service_id: Option<Uuid>,
    pub name: String,
    /// What runs in it: a service's container (app), or one of Meridian's own.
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
    pub board: Board,
    /// Its MagicDNS name, where the other servers reach it; null until it has said one.
    #[schema(required)]
    pub tailnet_name: Option<String>,
    /// Its tailnet IPv4 address, as its last report said; null until one said.
    #[schema(required)]
    pub tailnet_ip: Option<String>,
    /// Its container subnet, such as 10.211.2.0/24, when it is a node; null otherwise.
    #[schema(required)]
    pub subnet: Option<String>,
    /// Whether the tailnet routes its container subnet to it, as its last report said; null until one said, or when it isn't a node.
    #[schema(required)]
    pub subnet_routed: Option<bool>,
    /// How its logs are shipping to history, as its agent last reported; null before it has said.
    #[schema(required)]
    pub log_shipping: Option<LogShipping>,
}

// How a server's logs are shipping. A blank error is null.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct LogShipping {
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub last_batch_at: Option<OffsetDateTime>,
    pub rows_dropped_1h: i64,
    #[schema(required)]
    pub last_error: Option<String>,
}

/// Both keys are required, so a missing key is a 422 and never a clear. Null latitude and longitude take the server off the map.
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct LocationRequest {
    #[serde(default)]
    #[schema(value_type = Option<f64>, required)]
    pub latitude: Field<f64>,
    #[serde(default)]
    #[schema(value_type = Option<f64>, required)]
    pub longitude: Field<f64>,
}

// `GET /api/servers`.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Query)]
pub struct ListServersParams {
    #[serde(default)]
    pub q: String,
    /// Only servers whose agent is not reporting: gone silent, or never heard from.
    #[serde(default)]
    pub silent: bool,
}
