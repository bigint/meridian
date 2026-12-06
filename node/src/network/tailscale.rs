//! What Tailscale says of this server, asked of `tailscaled`'s local API on
//! its socket, which the installer mounts into meridian-node read-only: its
//! tailnet address, and whether the tailnet routes this node's container
//! subnet to it. Both go in every report; the server page warns about a
//! subnet that isn't routed, which no container on another node then
//! reaches.

use std::net::Ipv4Addr;
use std::path::PathBuf;
use std::time::Duration;

use serde::Deserialize;

use crate::env_or;

/// Where `tailscaled` listens unless `MERIDIAN_TAILSCALE_SOCKET` says
/// otherwise.
pub const DEFAULT_SOCKET: &str = "/var/run/tailscale/tailscaled.sock";
/// The host name the local API answers to.
const STATUS_URL: &str = "http://local-tailscaled.sock/localapi/v0/status?peers=false";
/// How long one question may take.
const TIMEOUT: Duration = Duration::from_secs(5);

/// What Tailscale says of this server.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Status {
    /// Its tailnet IPv4 address; none before Tailscale has one.
    pub ip: Option<Ipv4Addr>,
    /// The subnet routes the tailnet sends to it: those it advertises that
    /// were approved, and for which it is the one router.
    pub routes: Vec<String>,
}

impl Status {
    /// Whether the tailnet routes `subnet` (`10.211.3.0/24`) here.
    pub fn routes_subnet(&self, subnet: &str) -> bool {
        self.routes.iter().any(|route| route == subnet)
    }
}

#[derive(Deserialize)]
struct Wire {
    #[serde(rename = "Self")]
    me: Option<Me>,
}

#[derive(Deserialize)]
struct Me {
    #[serde(rename = "TailscaleIPs", default)]
    ips: Vec<String>,
    #[serde(rename = "PrimaryRoutes", default)]
    primary_routes: Vec<String>,
}

/// Asks `tailscaled` at `MERIDIAN_TAILSCALE_SOCKET` how this server stands;
/// `None`, logged at debug, when it couldn't be asked or didn't answer
/// with a status, such as with no socket mounted.
pub async fn status() -> Option<Status> {
    let socket = PathBuf::from(env_or("MERIDIAN_TAILSCALE_SOCKET", DEFAULT_SOCKET));
    match ask(socket).await {
        Ok(status) => Some(status),
        Err(err) => {
            tracing::debug!(error = %err, "tailscale status");
            None
        }
    }
}

async fn ask(socket: PathBuf) -> Result<Status, reqwest::Error> {
    let client = reqwest::Client::builder()
        .unix_socket(socket)
        .timeout(TIMEOUT)
        .build()?;
    let wire: Wire = client
        .get(STATUS_URL)
        .send()
        .await?
        .error_for_status()?
        .json()
        .await?;
    let me = wire.me.unwrap_or(Me {
        ips: Vec::new(),
        primary_routes: Vec::new(),
    });
    Ok(Status {
        ip: me.ips.iter().find_map(|ip| ip.parse().ok()),
        routes: me.primary_routes,
    })
}
