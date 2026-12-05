//! Cloudflare, kept in step with Meridian's record. One tunnel that every
//! node's connector serves (its token sealed for `vault::Binding::TunnelToken`),
//! and a proxied CNAME to it for each of every service's domains in a zone
//! the token sees, made and removed only by Meridian (`dns_records`). A
//! domain in no such zone is served all the same, with no record: someone
//! else sends it to the tunnel, such as a Cloudflare for SaaS custom
//! hostname whose fallback origin is on it. The proxy on the node a request
//! lands on sends it on, over the tailnet, to the node its service runs on;
//! Cloudflare terminates TLS at its edge.
//!
//! The API token is the global secret `cloudflare_api_token`, checked
//! before it is kept: the zones it sees must all be in one account, where
//! the tunnel is made ([`Reconciler::save_token`]).
//!
//! Interface others use:
//! - [`Reconciler::kick`] (through `AppState::changed`), [`Reconciler::last`],
//!   [`Reconciler::client`] and [`Client::list_zones`]: the domains
//!   endpoints check a domain has a zone.
//! - [`token`], [`has_token`], [`zone_for`], [`tunnel_target`]: the domains
//!   and integrations endpoints.
//! - [`tunnel_token`]: `/agent/desired`, for the nodes' connector.
//! - [`rows::put_connectors`]: `/agent/reports`, the connectors each node
//!   runs, by which the reconciler tells whose each of the tunnel's
//!   connectors is.
//! - [`CloudflareError::Api`] / [`ApiAnswer`]: an answer Cloudflare refused,
//!   whose message pages show.
//!
//! Background: the reconciler, in [`spawn`].

mod client;
mod pass;
mod reconciler;
pub mod rows;
mod settings;

use std::collections::{BTreeMap, BTreeSet};
use std::fmt;

use serde::{Deserialize, Deserializer};
use sqlx::PgExecutor;

use self::client::{Client, Record};
pub use self::reconciler::{Reconciler, spawn};
use crate::store::Store;
use crate::vault::{Binding, Secret, Vault, VaultError, secrets};

/// Where the tunnel sends every request: the proxy's tunnel listener on the
/// node's network, which trusts the connector's forwarded headers and routes
/// by Host.
pub const ORIGIN: &str = "http://meridian-proxy:8080";
/// How often the reconciler makes a pass unkicked.
pub const EVERY: std::time::Duration = std::time::Duration::from_secs(30);

#[derive(Debug, thiserror::Error)]
pub enum CloudflareError {
    #[error("cloudflare: keeping the token needs MERIDIAN_SECRETS_KEY")]
    NoVault,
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
    /// Whether this is Cloudflare saying the thing isn't there: a 404 in
    /// Cloudflare's own envelope, not one from anything on the way.
    pub fn is_not_found(&self) -> bool {
        matches!(self, Self::Api(answer) if answer.status == 404 && answer.code.is_some())
    }
}

/// An answer Cloudflare refused. Its messages are Cloudflare's own, and
/// never carry the token.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ApiAnswer {
    pub status: u16,
    /// Cloudflare's first error code, if any.
    pub code: Option<i64>,
    pub messages: Vec<String>,
}

impl ApiAnswer {
    /// A refusal a person can act on, put as Cloudflare would put it.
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

/// A DNS zone the token can see.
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

/// Reads a JSON `null` as the type's default, as Cloudflare sends `null`
/// for strings and lists it has nothing in.
fn or_default<'de, D, T>(deserializer: D) -> Result<T, D::Error>
where
    D: Deserializer<'de>,
    T: Deserialize<'de> + Default,
{
    Ok(Option::<T>::deserialize(deserializer)?.unwrap_or_default())
}

/// The zone `domain` is a name in, the longest when several are: the zone
/// itself, or a name under it.
pub fn zone_for<'z>(zones: &'z [Zone], domain: &str) -> Option<&'z Zone> {
    zones
        .iter()
        .filter(|z| {
            let name = z.name.to_lowercase();
            domain == name || domain.ends_with(&format!(".{name}"))
        })
        .max_by_key(|z| z.name.len())
}

/// The name a tunnel's CNAMEs point at.
pub fn tunnel_target(tunnel_id: &str) -> String {
    format!("{tunnel_id}.cfargotunnel.com")
}

/// The API token kept in Settings: `None` when there is none, or no vault
/// to open it with.
pub async fn token(
    store: &Store,
    vault: Option<&Vault>,
) -> Result<Option<String>, CloudflareError> {
    let Some(vault) = vault else { return Ok(None) };
    Ok(secrets::get(store.read(), vault, Secret::CloudflareApiToken).await?)
}

/// Whether an API token is kept, without opening it.
pub async fn has_token(db: impl PgExecutor<'_>) -> Result<bool, CloudflareError> {
    Ok(secrets::exists(db, Secret::CloudflareApiToken).await?)
}

/// The token every node's connector runs the tunnel with: `None` while the
/// tunnel isn't made, or with no vault.
pub async fn tunnel_token(
    db: impl PgExecutor<'_>,
    vault: Option<&Vault>,
) -> Result<Option<String>, CloudflareError> {
    let Some(vault) = vault else { return Ok(None) };
    let sealed = sqlx::query_scalar::<_, Option<Vec<u8>>>(
        "SELECT token FROM tunnel WHERE id = 1 AND tunnel_id IS NOT NULL AND token IS NOT NULL",
    )
    .fetch_optional(db)
    .await?
    .flatten();
    Ok(sealed
        .map(|sealed| vault.open_str(Binding::TunnelToken, &sealed))
        .transpose()?)
}

/// How the last pass went.
#[derive(Clone, Debug, Default)]
pub struct Status {
    pub problems: Vec<String>,
    /// The problems that name one domain, by name: the record it wanted for
    /// that domain and couldn't make.
    pub domains: BTreeMap<String, String>,
    /// The domains in no zone the token sees: served all the same, with no
    /// record of Meridian's. Someone else sends them to the tunnel, such as
    /// a Cloudflare for SaaS custom hostname whose fallback origin is on it.
    pub outside: BTreeSet<String>,
}
