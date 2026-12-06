//! Integrations: the keys Meridian reaches other services with, the
//! Cloudflare tunnel, and every service's domains.

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::openapi::RefOr;
use utoipa::openapi::schema::Schema;
use utoipa::{IntoParams, ToSchema};
use uuid::Uuid;

use super::schema::nullable_enum;

// Where a value Meridian uses comes from: kept in its settings, or its
// environment.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum ValueSource {
    Settings,
    Environment,
}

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

#[allow(
    clippy::doc_markdown,
    reason = "the doc comments are the contract's descriptions, word for word"
)]
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct Integration {
    /// Such as GITHUB_PAT.
    pub key: String,
    pub removable: bool,
    pub set: bool,
    #[schema(schema_with = integration_from, required)]
    pub from: Option<ValueSource>,
    /// How it is doing, in a few words.
    #[schema(required)]
    pub status: Option<String>,
    #[schema(schema_with = integration_tone, required)]
    pub tone: Option<Tone>,
    pub problems: Vec<String>,
}

fn integration_from() -> RefOr<Schema> {
    nullable_enum::<ValueSource>(Some("Where the value in use comes from."))
}

fn integration_tone() -> RefOr<Schema> {
    nullable_enum::<Tone>(None)
}

// The keys come in a fixed order.
#[allow(
    clippy::doc_markdown,
    reason = "the doc comments are the contract's descriptions, word for word"
)]
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct IntegrationList {
    pub keys: Vec<Integration>,
    /// False without MERIDIAN_SECRETS_KEY, which seals the secrets.
    pub can_keep: bool,
    /// The Cloudflare tunnel every node runs a connector of; empty while Cloudflare isn't connected.
    pub tunnels: Vec<IntegrationTunnel>,
    /// Every service's domains, by name, with their DNS records as Meridian last made them.
    pub domains: Vec<IntegrationDomain>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct IntegrationTunnel {
    /// The name Meridian gave it at Cloudflare.
    pub name: String,
    /// Cloudflare's id for it; null until Cloudflare made it.
    #[schema(required)]
    pub id: Option<String>,
    /// What Cloudflare last said, such as inactive, healthy, degraded or down; null until checked.
    #[schema(required)]
    pub status: Option<String>,
    /// How many connections the nodes' connectors hold open.
    #[schema(value_type = isize)]
    pub connections: usize,
    /// Why the last check or make failed.
    #[schema(required)]
    pub error: Option<String>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub checked_at: Option<OffsetDateTime>,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct IntegrationDomain {
    pub name: String,
    pub service_id: Uuid,
    pub service_name: String,
    pub project_id: Uuid,
    pub project_name: String,
    /// The CNAME's content, the tunnel's <id>.cfargotunnel.com; null while there is no tunnel. For a domain outside the zones, where to send it.
    #[schema(required)]
    pub target: Option<String>,
    #[schema(schema_with = domain_dns, required)]
    pub dns: Option<DnsState>,
    #[schema(required)]
    pub dns_error: Option<String>,
}

fn domain_dns() -> RefOr<Schema> {
    nullable_enum::<DnsState>(Some(
        "ok: Meridian made the CNAME to the tunnel. pending: not made yet. problem: the last pass couldn't make it (dns_error says why). outside: in no zone the token sees, so served with no record of Meridian's; someone else sends it to the tunnel, such as a Cloudflare for SaaS custom hostname. null while Cloudflare isn't connected.",
    ))
}

// No `Debug`: the value may be a secret.
#[derive(Clone, Deserialize, ToSchema)]
pub struct IntegrationValue {
    // A missing value is a blank one, so `{}` is refused as "can't be blank".
    #[serde(default)]
    #[schema(required = true)]
    pub value: String,
}

// What Cloudflare refused to delete when its token was forgotten.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct IntegrationRemoved {
    pub left: Vec<String>,
}

// `PUT` and `DELETE /api/integrations/{key}`.
#[derive(Debug, Clone, Deserialize, IntoParams)]
#[into_params(parameter_in = Path)]
pub struct IntegrationKeyParams {
    pub key: String,
}
