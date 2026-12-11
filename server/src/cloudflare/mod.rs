//! The API token's zones must all be in one account, where the fleet's one tunnel is made.

mod client;
mod pass;
mod reconciler;
pub mod rows;
mod settings;

use std::collections::{BTreeMap, BTreeSet};
use std::fmt;

use serde::{Deserialize, Deserializer, Serialize};
use sqlx::PgExecutor;
use uuid::Uuid;

use self::client::{Client, Record};
pub use self::reconciler::{Reconciler, spawn};
use crate::regions;
use crate::servers::Server;
use crate::store::Store;
use crate::vault::{Binding, Secret, Vault, VaultError, secrets};

/// The proxy's tunnel listener, which trusts the connector's forwarded headers and routes by Host.
pub const ORIGIN: &str = "http://meridian-proxy:8080";
pub const EVERY: std::time::Duration = std::time::Duration::from_secs(30);
/// Cloudflare runs at most this many connectors of one tunnel.
pub const MAX_CONNECTORS: usize = 25;
/// The key of the fleet's one tunnel in `tunnels.region`.
pub const WORLD_TUNNEL: &str = "world";

/// The edges that run the tunnel's connector: every region's first edge, then every region's second,
/// and so on, by id inside a region, up to the limit. Edges with no region come last.
pub fn connectors(nodes: &[Server]) -> Vec<Uuid> {
    let mut groups: Vec<Vec<Uuid>> = vec![Vec::new(); regions::ALL.len()];
    let mut rest = Vec::new();
    for node in nodes.iter().filter(|n| n.is_edge()) {
        let group = node
            .region()
            .and_then(|code| regions::ALL.iter().position(|r| r.code == code));
        match group {
            Some(i) => groups[i].push(node.id),
            None => rest.push(node.id),
        }
    }
    for group in &mut groups {
        group.sort_unstable();
    }
    rest.sort_unstable();
    let rounds = groups.iter().map(Vec::len).max().unwrap_or(0);
    let mut out = Vec::new();
    for round in 0..rounds {
        out.extend(groups.iter().filter_map(|g| g.get(round)));
    }
    out.extend(rest);
    out.truncate(MAX_CONNECTORS);
    out
}

#[derive(Debug, thiserror::Error)]
pub enum CloudflareError {
    #[error(transparent)]
    Api(ApiAnswer),
    #[error("cloudflare: can't be reached")]
    Http(#[source] reqwest::Error),
    #[error("cloudflare: the answer couldn't be read")]
    Read(#[source] reqwest::Error),
    #[error("cloudflare: the answer's result couldn't be read")]
    Result(#[source] serde_json::Error),
    #[error("cloudflare")]
    Store(#[from] sqlx::Error),
    #[error("cloudflare")]
    Secret(#[from] secrets::SecretError),
    #[error("tunnel token")]
    Vault(#[from] VaultError),
}

impl CloudflareError {
    /// A 404 in Cloudflare's own envelope, not one from anything on the way.
    pub fn is_not_found(&self) -> bool {
        matches!(self, Self::Api(answer) if answer.status == 404 && answer.code.is_some())
    }
}

/// Its messages are Cloudflare's own and never carry the token.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ApiAnswer {
    pub status: u16,
    pub code: Option<i64>,
    pub messages: Vec<String>,
}

impl ApiAnswer {
    fn refused(message: String) -> Self {
        Self {
            status: 422,
            code: None,
            messages: vec![message],
        }
    }
}

impl fmt::Display for ApiAnswer {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        if self.messages.is_empty() {
            write!(f, "Cloudflare answered {}", self.status)
        } else {
            write!(f, "Cloudflare: {}", self.messages.join("; "))
        }
    }
}

impl std::error::Error for ApiAnswer {}

#[derive(Clone, Debug, Default, Deserialize, PartialEq, Eq)]
pub struct Zone {
    #[serde(default, deserialize_with = "or_default")]
    pub id: String,
    #[serde(default, deserialize_with = "or_default")]
    pub name: String,
    #[serde(default, deserialize_with = "or_default")]
    pub status: String,
    #[serde(default, deserialize_with = "or_default")]
    pub account: ZoneAccount,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq, Eq)]
pub struct ZoneAccount {
    #[serde(default, deserialize_with = "or_default")]
    pub id: String,
    #[serde(default, deserialize_with = "or_default")]
    pub name: String,
}

/// Cloudflare sends `null` for empty strings and lists.
fn or_default<'de, D, T>(deserializer: D) -> Result<T, D::Error>
where
    D: Deserializer<'de>,
    T: Deserialize<'de> + Default,
{
    Ok(Option::<T>::deserialize(deserializer)?.unwrap_or_default())
}

/// The longest when several zones match.
pub fn zone_for<'z>(zones: &'z [Zone], domain: &str) -> Option<&'z Zone> {
    zones
        .iter()
        .filter(|z| {
            let name = z.name.to_lowercase();
            domain == name || domain.ends_with(&format!(".{name}"))
        })
        .max_by_key(|z| z.name.len())
}

pub fn tunnel_target(tunnel_id: &str) -> String {
    format!("{tunnel_id}.cfargotunnel.com")
}

pub async fn token(store: &Store, vault: &Vault) -> Result<Option<String>, CloudflareError> {
    Ok(secrets::get(store.read(), vault, Secret::CloudflareApiToken).await?)
}

pub async fn has_token(db: impl PgExecutor<'_>) -> Result<bool, CloudflareError> {
    Ok(secrets::exists(db, Secret::CloudflareApiToken).await?)
}

/// Each tunnel's token, still sealed, for the tunnels Cloudflare has made.
pub async fn sealed_tunnel_tokens(
    db: impl PgExecutor<'_>,
) -> Result<BTreeMap<String, Vec<u8>>, sqlx::Error> {
    Ok(sqlx::query_as::<_, (String, Vec<u8>)>(
        "SELECT region, token FROM tunnels WHERE tunnel_id IS NOT NULL AND token IS NOT NULL",
    )
    .fetch_all(db)
    .await?
    .into_iter()
    .collect())
}

pub fn open_tunnel_token(vault: &Vault, sealed: &[u8]) -> Result<String, CloudflareError> {
    Ok(vault.open_str(Binding::TunnelToken, sealed)?)
}

#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Status {
    pub problems: Vec<String>,
    pub domains: BTreeMap<String, String>,
    /// The tunnel each domain's record points at.
    pub targets: BTreeMap<String, String>,
    /// Served with no record of Meridian's: someone else, such as Cloudflare for SaaS, sends them to the tunnel.
    pub outside: BTreeSet<String>,
}
