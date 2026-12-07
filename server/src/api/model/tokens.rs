use serde::{Deserialize, Serialize};
use time::OffsetDateTime;
use ts_rs::TS;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize, TS)]
#[serde(rename_all = "lowercase")]
pub enum JoinRole {
    Builder,
    Node,
}

/// A builder, a node or both; the control server is set up with install.sh --role control.
#[derive(Debug, Clone, Deserialize, TS)]
pub struct JoinTokenInput {
    pub roles: Vec<JoinRole>,
}

// No `Debug`: the command carries the token, shown once.
#[derive(Clone, Serialize, TS)]
pub struct JoinTokenCreated {
    pub command: String,
    #[serde(with = "time::serde::rfc3339")]
    #[ts(as = "String")]
    pub expires_at: OffsetDateTime,
}
