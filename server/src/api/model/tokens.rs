//! Agent tokens, and the one-time tokens that join a server.

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::ToSchema;
use uuid::Uuid;

use super::common::NamedRef;
use super::field::Field;
use super::servers::ServerSummary;

// A fleet token is any server's; another is its server's own.
#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct AgentTokenInfo {
    pub id: Uuid,
    pub label: String,
    pub fleet: bool,
    #[schema(required)]
    pub server: Option<NamedRef>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub last_used_at: Option<OffsetDateTime>,
    #[serde(with = "time::serde::rfc3339::option")]
    #[schema(required)]
    pub revoked_at: Option<OffsetDateTime>,
    #[serde(with = "time::serde::rfc3339")]
    pub created_at: OffsetDateTime,
}

#[derive(Debug, Clone, Serialize, ToSchema)]
pub struct AgentTokenList {
    /// The command that runs the agent, with `<token>` for the reader to fill
    /// in. The agent gets full access to Docker on that host.
    pub install: String,
    pub tokens: Vec<AgentTokenInfo>,
    pub silent: Vec<ServerSummary>,
    pub never: Vec<ServerSummary>,
}

/// Every key is required, so a missing key is a 422.
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct AgentTokenInput {
    #[serde(default)]
    #[schema(value_type = String, required)]
    pub label: Field<String>,
    #[serde(default)]
    #[schema(value_type = bool, required)]
    pub fleet: Field<bool>,
}

// No `Debug`: it carries the token, shown once.
#[derive(Clone, Serialize, ToSchema)]
pub struct AgentTokenCreated {
    pub id: Uuid,
    pub token: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, ToSchema)]
#[serde(rename_all = "lowercase")]
pub enum JoinRole {
    Builder,
    Node,
}

/// A server added from Meridian is a builder, a node or both. The control server runs Meridian itself and is set up with install.sh --role control.
#[derive(Debug, Clone, Deserialize, ToSchema)]
pub struct JoinTokenInput {
    #[schema(inline)]
    pub roles: Vec<JoinRole>,
}

// No `Debug`: the command carries the token, shown once.
#[derive(Clone, Serialize, ToSchema)]
pub struct JoinTokenCreated {
    pub command: String,
    #[serde(with = "time::serde::rfc3339")]
    pub expires_at: OffsetDateTime,
}
