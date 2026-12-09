use std::collections::BTreeMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use sqlx::PgExecutor;
use sqlx::types::Json;
use time::OffsetDateTime;

pub type Labels = BTreeMap<String, String>;

#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord, Hash, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Role {
    Control,
    Builder,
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

    pub fn parse(word: &str) -> Option<Self> {
        Self::ALL.into_iter().find(|r| r.as_str() == word)
    }
}

#[derive(Clone, Debug, sqlx::FromRow)]
pub struct Server {
    pub id: Uuid,
    pub machine_id: Option<String>,
    pub name: String,
    pub hostname: String,
    pub labels: Json<Labels>,
    pub latitude: Option<f64>,
    pub longitude: Option<f64>,
    pub agent_version: Option<String>,
    pub interval_seconds: Option<i64>,
    pub last_seen_at: Option<OffsetDateTime>,
    pub node_seen_at: Option<OffsetDateTime>,
    pub roles: Json<Vec<Role>>,
    pub node_index: Option<i64>,
    /// Its address on `meridian0`, as [`mesh_address`](Self::mesh_address) gives it.
    pub mesh_index: Option<i64>,
    pub wg_key: Option<String>,
    pub endpoint: Option<String>,
    pub lan_address: Option<String>,
    pub public_ip: Option<String>,
    /// Where its WireGuard handshakes come from, as a server with an endpoint sees them.
    pub nat_ip: Option<String>,
    pub proxy_address: Option<String>,
    pub memory_free: Option<i64>,
    pub collect_health: Option<sqlx::types::Json<serde_json::Value>>,
    /// Takes public traffic: runs its region's tunnel connector and gets the public routes.
    pub edge: bool,
    pub deleted_at: Option<OffsetDateTime>,
}

impl Server {
    pub fn has_role(&self, role: Role) -> bool {
        self.roles.contains(&role)
    }

    pub fn is_live_node(&self) -> bool {
        self.deleted_at.is_none() && self.node_index.is_some()
    }

    pub fn mesh_address(&self) -> Option<std::net::Ipv4Addr> {
        self.mesh_index
            .and_then(meridian_proto::node::mesh::address)
    }

    pub fn short_name(&self) -> &str {
        short_name(&self.name)
    }

    pub fn is_edge(&self) -> bool {
        self.is_live_node() && self.edge
    }

    /// Its `region` label, or [`DEFAULT_REGION`], which every node without one shares.
    pub fn region(&self) -> String {
        region_of(self.labels.get("region").map(String::as_str))
    }
}

/// `EU` and ` eu ` are one region, with one tunnel.
fn region_of(label: Option<&str>) -> String {
    label
        .map(str::trim)
        .filter(|region| !region.is_empty())
        .map_or_else(|| DEFAULT_REGION.to_owned(), str::to_lowercase)
}

pub const DEFAULT_REGION: &str = "global";

pub fn short_name(name: &str) -> &str {
    if crate::ingest::is_ip(name) {
        return name;
    }
    name.split('.').next().unwrap_or(name)
}

pub async fn get(db: impl PgExecutor<'_>, id: Uuid) -> Result<Option<Server>, sqlx::Error> {
    sqlx::query_as::<_, Server>(
        "SELECT id, machine_id, name, hostname, labels,
             latitude, longitude, agent_version, interval_seconds, last_seen_at, node_seen_at,
             roles, node_index, mesh_index, wg_key, endpoint, lan_address, public_ip, nat_ip,
             proxy_address, memory_free, collect_health, edge, deleted_at
           FROM servers WHERE id = $1",
    )
    .bind(id)
    .fetch_optional(db)
    .await
}

pub async fn live_nodes(db: impl PgExecutor<'_>) -> Result<Vec<Server>, sqlx::Error> {
    sqlx::query_as::<_, Server>(
        "SELECT id, machine_id, name, hostname, labels,
             latitude, longitude, agent_version, interval_seconds, last_seen_at, node_seen_at,
             roles, node_index, mesh_index, wg_key, endpoint, lan_address, public_ip, nat_ip,
             proxy_address, memory_free, collect_health, edge, deleted_at
           FROM servers WHERE deleted_at IS NULL AND node_index IS NOT NULL ORDER BY id",
    )
    .fetch_all(db)
    .await
}

/// The servers not deleted among these, or all of them.
pub async fn alive_in(
    db: impl PgExecutor<'_>,
    ids: Option<&[Uuid]>,
) -> Result<Vec<Server>, sqlx::Error> {
    sqlx::query_as::<_, Server>(
        "SELECT id, machine_id, name, hostname, labels,
             latitude, longitude, agent_version, interval_seconds, last_seen_at, node_seen_at,
             roles, node_index, mesh_index, wg_key, endpoint, lan_address, public_ip, nat_ip,
             proxy_address, memory_free, collect_health, edge, deleted_at
           FROM servers WHERE deleted_at IS NULL
             AND ($1::uuid[] IS NULL OR id = ANY($1))
           ORDER BY id",
    )
    .bind(ids)
    .fetch_all(db)
    .await
}

#[cfg(test)]
mod tests {
    #[test]
    fn a_region_is_one_whatever_its_case_or_spacing() {
        for label in ["EU", " eu ", "Eu\t"] {
            assert_eq!(super::region_of(Some(label)), "eu");
        }
    }

    #[test]
    fn a_server_with_no_region_or_an_empty_one_is_in_the_default_region() {
        assert_eq!(super::region_of(None), super::DEFAULT_REGION);
        assert_eq!(super::region_of(Some("  ")), super::DEFAULT_REGION);
    }
}
