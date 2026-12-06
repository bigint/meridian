//! Cloudflare: the token, the tunnel, and every service's domains.

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::ToSchema;
use uuid::Uuid;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum Tone {
    Ok,
    Warn,
    Bad,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum DnsState {
    Ok,
    Pending,
    Problem,
    Outside,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Cloudflare {
    pub token_set: bool,
    /// How it is doing, in a few words; null while the token isn't set.
    #[schema(required)]
    pub status: Option<String>,
    #[schema(required)]
    pub tone: Option<Tone>,
    pub problems: Vec<String>,
    /// The tunnel every node runs a connector of; null while Cloudflare isn't connected.
    #[schema(required)]
    pub tunnel: Option<CloudflareTunnel>,
    /// Every service's domains, by name, with their DNS records as Meridian last made them.
    pub domains: Vec<CloudflareDomain>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct CloudflareTunnel {
    /// The name Meridian gave it at Cloudflare.
    pub name: String,
    /// What Cloudflare last said, such as inactive, healthy, degraded or down; null until checked.
    #[schema(required)]
    pub status: Option<String>,
    /// How many connections the nodes' connectors hold open.
    pub connections: usize,
    /// Why the last check or make failed.
    #[schema(required)]
    pub error: Option<String>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub checked_at: Option<OffsetDateTime>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct CloudflareDomain {
    pub name: String,
    pub service_id: Uuid,
    pub service_name: String,
    pub project_id: Uuid,
    pub project_name: String,
    /// The CNAME's content, the tunnel's <id>.cfargotunnel.com; null while there is no tunnel. For a domain outside the zones, where to send it.
    #[schema(required)]
    pub target: Option<String>,
    /// ok: Meridian made the CNAME to the tunnel. pending: not made yet. problem: the last pass couldn't make it (dns_error says why). outside: in no zone the token sees, so served with no record of Meridian's; someone else sends it to the tunnel, such as a Cloudflare for SaaS custom hostname. null while Cloudflare isn't connected.
    #[schema(required)]
    pub dns: Option<DnsState>,
    #[schema(required)]
    pub dns_error: Option<String>,
}

// No `Debug`: the value is a secret.
#[derive(Clone, Deserialize, ToSchema)]
pub struct CloudflareToken {
    // A missing value is a blank one, so `{}` is refused as "can't be blank".
    #[serde(default)]
    #[schema(required = true)]
    pub value: String,
}

// What Cloudflare refused to delete when its token was forgotten.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct CloudflareRemoved {
    pub left: Vec<String>,
}
