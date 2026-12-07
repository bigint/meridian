use std::net::Ipv4Addr;
use std::time::Duration;

use serde::Deserialize;

const SOCKET: &str = "/var/run/tailscale/tailscaled.sock";
const STATUS_URL: &str = "http://local-tailscaled.sock/localapi/v0/status?peers=false";
const TIMEOUT: Duration = Duration::from_secs(5);

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Status {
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
