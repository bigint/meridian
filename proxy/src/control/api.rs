//! The control API's bodies. The format is the proxy's own: the CLI is its only
//! client.

use serde::{Deserialize, Serialize};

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
