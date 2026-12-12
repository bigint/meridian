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
    pub last_seen_at: Option<OffsetDateTime>,
    pub node_seen_at: Option<OffsetDateTime>,
    pub roles: Json<Vec<Role>>,
    pub node_index: Option<i64>,
    /// Proves a rejoining server is the same machine.
    #[sqlx(rename = "server_key")]
    pub key: String,
    pub private_address: Option<String>,
    /// The host name the installer looked `private_address` up by.
    pub private_name: Option<String>,
    pub proxy_address: Option<String>,
    pub memory_free: Option<i64>,
    pub collect_health: Option<sqlx::types::Json<serde_json::Value>>,
    /// Takes public traffic: runs the world tunnel's connector when the connector limit allows, and gets the public routes.
    pub edge: bool,
    /// How many builds it runs at once, when a builder.
    pub build_concurrency: i32,
    /// A code from [`crate::regions`], set from the UI; none until a user or its place sets one.
    pub region: Option<String>,
    pub deleted_at: Option<OffsetDateTime>,
}

impl Server {
    pub fn has_role(&self, role: Role) -> bool {
        self.roles.contains(&role)
    }

    pub fn is_live_node(&self) -> bool {
        self.deleted_at.is_none() && self.node_index.is_some()
    }

    pub fn private_address(&self) -> Option<std::net::Ipv4Addr> {
        self.private_address.as_deref()?.parse().ok()
    }

    pub fn short_name(&self) -> &str {
        short_name(&self.name)
    }

    pub fn is_edge(&self) -> bool {
        self.is_live_node() && self.edge
    }

    pub fn region(&self) -> Option<&str> {
        self.region.as_deref()
    }
}

pub fn short_name(name: &str) -> &str {
    if crate::ingest::is_ip(name) {
        return name;
    }
    name.split('.').next().unwrap_or(name)
}

pub async fn get(db: impl PgExecutor<'_>, id: Uuid) -> Result<Option<Server>, sqlx::Error> {
    sqlx::query_as::<_, Server>(
        "SELECT id, machine_id, name, hostname, labels,
             latitude, longitude, agent_version, last_seen_at, node_seen_at,
             roles, node_index, server_key, private_address, private_name,
             proxy_address, memory_free, collect_health, edge, build_concurrency, region, deleted_at
           FROM servers WHERE id = $1",
    )
    .bind(id)
    .fetch_optional(db)
    .await
}

pub async fn live_nodes(db: impl PgExecutor<'_>) -> Result<Vec<Server>, sqlx::Error> {
    sqlx::query_as::<_, Server>(
        "SELECT id, machine_id, name, hostname, labels,
             latitude, longitude, agent_version, last_seen_at, node_seen_at,
             roles, node_index, server_key, private_address, private_name,
             proxy_address, memory_free, collect_health, edge, build_concurrency, region, deleted_at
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
             latitude, longitude, agent_version, last_seen_at, node_seen_at,
             roles, node_index, server_key, private_address, private_name,
             proxy_address, memory_free, collect_health, edge, build_concurrency, region, deleted_at
           FROM servers WHERE deleted_at IS NULL
             AND ($1::uuid[] IS NULL OR id = ANY($1))
           ORDER BY id",
    )
    .bind(ids)
    .fetch_all(db)
    .await
}
