use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use ts_rs::TS;
use uuid::Uuid;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "lowercase")]
pub enum Tone {
    Ok,
    Warn,
    Bad,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "lowercase")]
pub enum DnsState {
    Ok,
    Pending,
    Problem,
    Outside,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct Cloudflare {
    pub token_set: bool,
    /// How it is doing, in a few words; null while the token isn't set.
    pub status: Option<String>,
    pub tone: Option<Tone>,
    pub problems: Vec<String>,
    /// The fleet's one tunnel, whose connectors run on edges spread over regions, plus any older per-region tunnel until no record points at it.
    pub tunnels: Vec<CloudflareTunnel>,
    /// By name, with their DNS records as Meridian last made them.
    pub domains: Vec<CloudflareDomain>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct CloudflareTunnel {
    pub region: String,
    /// The name Meridian gave it at Cloudflare.
    pub name: String,
    /// Such as inactive, healthy, degraded or down; null until checked.
    pub status: Option<String>,
    /// How many connections the edges' connectors hold open.
    pub connections: usize,
    /// Why the last check or make failed.
    pub error: Option<String>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[ts(as = "Option<String>")]
    pub checked_at: Option<OffsetDateTime>,
}

#[derive(Debug, Clone, Serialize, TS)]
pub struct CloudflareDomain {
    pub name: String,
    pub service_id: Uuid,
    pub service_name: String,
    pub project_id: Uuid,
    pub project_name: String,
    /// ok, pending, problem (see dns_error), outside (no zone the token sees), or null while Cloudflare isn't connected.
    pub dns: Option<DnsState>,
    pub dns_error: Option<String>,
    /// The <id>.cfargotunnel.com of the tunnel its record points at; null until the pass chose one.
    pub target: Option<String>,
}

// No `Debug`: the value is a secret.
#[derive(Clone, Deserialize, TS)]
pub struct CloudflareToken {
    // A missing value is a blank one, so `{}` is refused as "can't be blank".
    #[serde(default)]
    pub value: String,
}

// What Cloudflare refused to delete when its token was forgotten.
#[derive(Debug, Clone, Serialize, TS)]
pub struct CloudflareRemoved {
    pub left: Vec<String>,
}
