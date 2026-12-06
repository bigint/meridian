//! The one-time tokens that join a server.

use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use utoipa::ToSchema;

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
