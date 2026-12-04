//! The record of one routed application, shared by the routing table, the
//! state file and the control API.

use serde::{Deserialize, Deserializer, Serialize};

/// One routed application: requests for any of its hosts go to its target.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Service {
    /// `<app>-<role>[-<destination>]`, matching [`valid_name`].
    pub name: String,
    /// The backend's `host:port`.
    pub target: String,
    /// The hosts it serves, normalized by the table.
    pub hosts: Vec<String>,
    /// Request headers copied into each access line as `req_<header>`.
    /// `null`, as Go the proxy wrote for none, reads as none.
    #[serde(default, deserialize_with = "null_as_empty")]
    pub log_request_headers: Vec<String>,
}

fn null_as_empty<'de, D: Deserializer<'de>>(deserializer: D) -> Result<Vec<String>, D::Error> {
    Option::<Vec<String>>::deserialize(deserializer).map(Option::unwrap_or_default)
}

/// Whether `name` is a service name: `^[a-z0-9][a-z0-9_-]*$`. A destination
/// may hold underscores, so a name may too.
pub fn valid_name(name: &str) -> bool {
    let mut bytes = name.bytes();
    bytes
        .next()
        .is_some_and(|b| b.is_ascii_lowercase() || b.is_ascii_digit())
        && bytes.all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'_' || b == b'-')
}
