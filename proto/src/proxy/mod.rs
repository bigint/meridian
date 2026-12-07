pub mod client;

use std::collections::HashMap;
use std::net::IpAddr;
use std::time::Duration;

use serde::{Deserialize, Serialize};

/// meridian-node shares this directory with the proxy's container through a volume.
pub const SOCKET: &str = "/run/meridian-proxy/control.sock";
/// A fresh id per proxy, so meridian-node knows which of old and new holds the socket.
pub const INSTANCE_ENV: &str = "MERIDIAN_PROXY_INSTANCE";

/// The proxy answers a deploy or remove only once old requests finish, or this passes.
pub const DRAIN_TIMEOUT: Duration = Duration::from_secs(30);
pub const SHUTDOWN_GRACE: Duration = Duration::from_secs(30);
/// The grace plus a few seconds to write the last log lines.
pub const STOP_TIMEOUT: Duration = Duration::from_secs(35);

pub type Routes = HashMap<String, Vec<String>>;

/// Until set, the mesh listener trusts no peer's forwarding headers.
pub type Peers = Vec<IpAddr>;

/// Replaces all its fields as a whole.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Mesh {
    #[serde(default)]
    pub routes: Routes,
    #[serde(default)]
    pub peers: Peers,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub region: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Service {
    pub name: String,
    pub target: String,
    pub hosts: Vec<String>,
}

/// Durations in milliseconds; missing or zero means the default.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct DeployRequest {
    #[serde(default)]
    pub target: String,
    #[serde(default)]
    pub hosts: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub health_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub health_timeout_ms: Option<u64>,
    /// Once it passes, the service is never switched to this target.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub wait_ms: Option<u64>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ErrorBody {
    pub error: String,
}
