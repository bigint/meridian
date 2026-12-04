//! The proxy's control API: HTTP over a Unix socket, served by
//! `meridian-proxy run`, called by `meridian-node` and the proxy's own CLI
//! through [`client::ControlClient`]. These are its bodies.

pub mod client;

use std::collections::HashMap;

use serde::{Deserialize, Deserializer, Serialize};

/// Where `meridian-proxy run` listens unless told otherwise. meridian-node
/// shares the directory with the proxy's container through a volume.
pub const DEFAULT_SOCKET: &str = "/run/meridian-proxy/control.sock";

/// Normalized host to the addresses of the other nodes' proxy that serve it.
pub type Routes = HashMap<String, Vec<String>>;

/// One routed application: requests for any of its hosts go to its target.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Service {
    /// `<app>-<role>[-<destination>]`.
    pub name: String,
    /// The backend's `host:port`.
    pub target: String,
    /// The hosts it serves, normalized by the proxy.
    pub hosts: Vec<String>,
    /// Request headers copied into each access line as `req_<header>`.
    /// `null`, as Go the proxy wrote for none, reads as none.
    #[serde(default, deserialize_with = "null_as_empty")]
    pub log_request_headers: Vec<String>,
}

fn null_as_empty<'de, D: Deserializer<'de>>(deserializer: D) -> Result<Vec<String>, D::Error> {
    Option::<Vec<String>>::deserialize(deserializer).map(Option::unwrap_or_default)
}

/// The body of `PUT /services/{name}`. Durations are in Go's syntax; a
/// missing, empty or zero one means the default.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct DeployRequest {
    #[serde(default)]
    pub target: String,
    #[serde(default)]
    pub hosts: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub health_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub health_timeout: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub drain_timeout: Option<String>,
    #[serde(default)]
    pub log_request_headers: Vec<String>,
    /// How long the deploy may queue and health-check. Once it passes, the
    /// service is never switched to this target.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub wait: Option<String>,
}

/// Every error answer's body.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ErrorBody {
    pub error: String,
}
