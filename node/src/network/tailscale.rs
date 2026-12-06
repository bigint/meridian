//! What Tailscale says of this server, asked of `tailscaled`'s local API on
//! its socket, which the installer mounts into meridian-node read-only: its
//! tailnet address, which goes in every report.

use std::net::Ipv4Addr;
use std::time::Duration;

use serde::Deserialize;

/// Where `tailscaled` listens.
const SOCKET: &str = "/var/run/tailscale/tailscaled.sock";
/// The host name the local API answers to.
const STATUS_URL: &str = "http://local-tailscaled.sock/localapi/v0/status?peers=false";
/// How long one question may take.
const TIMEOUT: Duration = Duration::from_secs(5);

/// What Tailscale says of this server.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Status {
    /// Its tailnet IPv4 address; none before Tailscale has one.
    pub ip: Option<Ipv4Addr>,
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
}

/// Asks `tailscaled` at [`SOCKET`] how this server stands;
/// `None`, logged at debug, when it couldn't be asked or didn't answer
/// with a status, such as with no socket mounted.
pub async fn status() -> Option<Status> {
    match ask().await {
        Ok(status) => Some(status),
        Err(err) => {
            tracing::debug!(error = %err, "tailscale status");
            None
        }
    }
}

async fn ask() -> Result<Status, reqwest::Error> {
    let client = reqwest::Client::builder()
        .unix_socket(SOCKET)
        .timeout(TIMEOUT)
        .build()?;
    let wire: Wire = client
        .get(STATUS_URL)
        .send()
        .await?
        .error_for_status()?
        .json()
        .await?;
    let ips = wire.me.map_or_default(|me| me.ips);
    Ok(Status {
        ip: ips.iter().find_map(|ip| ip.parse().ok()),
    })
}
