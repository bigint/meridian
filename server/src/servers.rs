//! A server as the database keeps it: the one row type that join, ingest,
//! placement, the fleet pages and the deployers all read, so none of them
//! keeps a copy that drifts.

use std::collections::BTreeMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use sqlx::PgExecutor;
use sqlx::types::Json;
use time::OffsetDateTime;

/// A server's labels, such as `region = eu`.
pub type Labels = BTreeMap<String, String>;

/// What a server does for Meridian.
#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Role {
    /// Runs Meridian itself.
    Control,
    /// Builds images.
    Builder,
    /// Runs services.
    Node,
}

impl Role {
    pub const ALL: [Self; 3] = [Self::Control, Self::Builder, Self::Node];

    pub fn as_str(self) -> &'static str {
        match self {
            Self::Control => "control",
            Self::Builder => "builder",
            Self::Node => "node",
        }
    }

    /// The role a word names, if any.
    pub fn parse(word: &str) -> Option<Self> {
        Self::ALL.into_iter().find(|r| r.as_str() == word)
    }
}

/// A row of `servers`. Read it with [`get`] or [`live_nodes`], or with your
/// own `query_as::<_, Server>` that selects its columns:
///
/// ```sql
/// SELECT id, machine_id, name, hostname, labels,
///   latitude, longitude, agent_version, interval_seconds, last_seen_at, node_seen_at,
///   roles, tailnet_name, tailnet_ip, node_index,
///   tailscale_id, subnet_routed, proxy_address, memory_free, collect_health, deleted_at
/// FROM servers ...
/// ```
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct Server {
    pub id: Uuid,
    /// The machine's `/etc/machine-id`, once an agent has reported from it.
    pub machine_id: Option<String>,
    pub name: String,
    pub hostname: String,
    pub labels: Json<Labels>,
    pub latitude: Option<f64>,
    pub longitude: Option<f64>,
    pub agent_version: Option<String>,
    /// How often the agent reports, in seconds, as it last said.
    pub interval_seconds: Option<i64>,
    /// When the agent's last snapshot came in.
    pub last_seen_at: Option<OffsetDateTime>,
    /// When its meridian-node was last heard from, fetching its desired
    /// state or reporting its units, kept at most every
    /// [`crate::desired::NODE_SEEN_EVERY`]; `None` until it first was.
    pub node_seen_at: Option<OffsetDateTime>,
    pub roles: Json<Vec<Role>>,
    /// Its MagicDNS name, where the other servers reach it; `None` until
    /// it says one, in its join or a report.
    pub tailnet_name: Option<String>,
    /// Its tailnet IPv4 address, as its last report said.
    pub tailnet_ip: Option<String>,
    /// Its container subnet 10.211.k.0/24 when it is a node.
    pub node_index: Option<i64>,
    /// The Tailscale node it joined from: its stable node ID.
    pub tailscale_id: Option<String>,
    /// Whether the tailnet routes its container subnet to it, as its last
    /// report said; `None` until one said.
    pub subnet_routed: Option<bool>,
    pub proxy_address: Option<String>,
    /// Free memory in bytes at the last snapshot.
    pub memory_free: Option<i64>,
    /// The agent's report on what it ships, a JSON object as it sent it.
    pub collect_health: Option<sqlx::types::Json<serde_json::Value>>,
    pub deleted_at: Option<OffsetDateTime>,
}

impl Server {
    pub fn has_role(&self, role: Role) -> bool {
        self.roles.contains(&role)
    }

    /// Whether the server can run services now: not deleted, and a node.
    pub fn is_live_node(&self) -> bool {
        self.deleted_at.is_none() && self.node_index.is_some()
    }

    /// "web-1" for "web-1.example.com"; an IP address stays whole.
    pub fn short_name(&self) -> &str {
        short_name(&self.name)
    }
}

/// "web-1" for "web-1.example.com"; an IP address stays whole.
pub fn short_name(name: &str) -> &str {
    if crate::ingest::is_ip(name) {
        return name;
    }
    name.split('.').next().unwrap_or(name)
}

/// The server with this id, deleted or not.
pub async fn get(db: impl PgExecutor<'_>, id: Uuid) -> Result<Option<Server>, sqlx::Error> {
    sqlx::query_as::<_, Server>(
        "SELECT id, machine_id, name, hostname, labels,
             latitude, longitude, agent_version, interval_seconds, last_seen_at, node_seen_at,
             roles, tailnet_name, tailnet_ip, node_index,
             tailscale_id, subnet_routed, proxy_address, memory_free, collect_health, deleted_at
           FROM servers WHERE id = $1",
    )
    .bind(id)
    .fetch_optional(db)
    .await
}

/// The nodes that can take a service: not deleted, with a node index, in id
/// order.
pub async fn live_nodes(db: impl PgExecutor<'_>) -> Result<Vec<Server>, sqlx::Error> {
    sqlx::query_as::<_, Server>(
        "SELECT id, machine_id, name, hostname, labels,
             latitude, longitude, agent_version, interval_seconds, last_seen_at, node_seen_at,
             roles, tailnet_name, tailnet_ip, node_index,
             tailscale_id, subnet_routed, proxy_address, memory_free, collect_health, deleted_at
           FROM servers WHERE deleted_at IS NULL AND node_index IS NOT NULL ORDER BY id",
    )
    .fetch_all(db)
    .await
}
