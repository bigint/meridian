//! The proxy's control API: HTTP over a Unix socket, served by
//! `meridian-proxy run`, called by `meridian-node` and the proxy's own
//! `list` through [`client::ControlClient`]. These are its bodies.

pub mod client;

use std::collections::HashMap;
use std::net::IpAddr;
use std::time::Duration;

use serde::{Deserialize, Serialize};

/// Where `meridian-proxy run` listens. meridian-node shares the directory
/// with the proxy's container through a volume.
pub const SOCKET: &str = "/run/meridian-proxy/control.sock";
/// The environment variable meridian-node gives each proxy it makes a
/// fresh id in, which the proxy answers `GET /instance` with: while a new
/// proxy starts beside the old one, meridian-node knows by it which of the
/// two holds the control socket.
pub const INSTANCE_ENV: &str = "MERIDIAN_PROXY_INSTANCE";

/// How long the proxy lets the requests on a target it no longer routes to
/// finish, after a deploy or a remove. It answers only once they have.
pub const DRAIN_TIMEOUT: Duration = Duration::from_secs(30);
/// How long a stopping proxy gives its connections to finish.
pub const SHUTDOWN_GRACE: Duration = Duration::from_secs(30);
/// How long whoever stops the proxy's container waits before Docker kills
/// it: the grace, and a few seconds to write its last log lines.
pub const STOP_TIMEOUT: Duration = Duration::from_secs(35);

/// Normalized host to the addresses of the other nodes' proxy that serve it.
pub type Routes = HashMap<String, Vec<String>>;

/// The addresses other nodes' proxies forward from, whose forwarding
/// headers the mesh listener believes. Until a list has been set, it
/// believes no peer's.
pub type Peers = Vec<IpAddr>;

/// The body of `PUT /mesh`: how this node's proxy works with the other
/// nodes'. It replaces all three as a whole.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct Mesh {
    #[serde(default)]
    pub routes: Routes,
    #[serde(default)]
    pub peers: Peers,
    /// The node's region, its hop in each request's `X-Meridian-Trace`.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub region: Option<String>,
}

/// One routed application: requests for any of its hosts go to its target.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Service {
    /// The app, `svc-<service id>`.
    pub name: String,
    /// The backend's `host:port`.
    pub target: String,
    /// The hosts it serves, normalized by the proxy.
    pub hosts: Vec<String>,
}

/// The body of `PUT /services/{name}`. Durations are in milliseconds; a
/// missing or zero one means the default.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct DeployRequest {
    #[serde(default)]
    pub target: String,
    #[serde(default)]
    pub hosts: Vec<String>,
    /// The path the health check GETs, as a request for the first of
    /// `hosts`; a missing or empty one only checks that the target takes a
    /// connection.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub health_path: Option<String>,
    /// How long the target has to answer healthy.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub health_timeout_ms: Option<u64>,
    /// How long the deploy may queue and health-check. Once it passes, the
    /// service is never switched to this target.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub wait_ms: Option<u64>,
}

/// Every error answer's body.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ErrorBody {
    pub error: String,
}
