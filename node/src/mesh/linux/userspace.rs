//! WireGuard in meridian-node's own process, for a kernel without the module, such
//! as an unprivileged LXC container's host: boringtun serves `wg0` on
//! `/dev/net/tun` for as long as meridian-node holds it, and takes its configuration
//! on WireGuard's userspace socket, as `wg` would send it.

use std::fmt::{self, Write as _};
use std::io;
use std::time::Duration;

use defguard_boringtun::device::{DeviceConfig, DeviceHandle};
use tokio::io::{AsyncBufReadExt as _, AsyncWriteExt as _, BufReader};
use tokio::net::UnixStream;

use super::plan::{KEEPALIVE_SECS, Wanted};
use crate::mesh::INTERFACE;
use crate::mesh::key::PrivateKey;

/// Where userspace WireGuard devices take their configuration, by
/// convention: `<dir>/<interface>.sock`.
const SOCKET_DIR: &str = "/var/run/wireguard";
/// How long the device may take to answer a configuration.
const ANSWER_TIMEOUT: Duration = Duration::from_secs(3);

/// The userspace device didn't start or didn't take the configuration.
#[derive(Debug, thiserror::Error)]
pub enum UserspaceError {
    #[error("starting it")]
    Start(#[source] defguard_boringtun::device::Error),
    #[error("starting it on a blocking thread")]
    StartTask(#[source] tokio::task::JoinError),
    #[error("its socket in {SOCKET_DIR}")]
    Socket(#[source] io::Error),
    #[error("it didn't answer within {}s", ANSWER_TIMEOUT.as_secs())]
    Timeout,
    #[error("it refused it: errno {0}")]
    Refused(String),
}

/// The running device. Dropping it stops the device, and `wg0` goes with
/// it.
pub struct Userspace {
    _device: DeviceHandle,
}

impl fmt::Debug for Userspace {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Userspace").finish_non_exhaustive()
    }
}

impl Userspace {
    /// Makes `wg0` a TUN device served by boringtun's threads.
    pub(super) async fn start() -> Result<Self, UserspaceError> {
        // Blocking work (the TUN device, sockets, threads), and boringtun
        // blocks SIGINT and SIGTERM on the calling thread for its own
        // signalfd: that must not be one of the runtime's workers.
        let device =
            tokio::task::spawn_blocking(|| DeviceHandle::new(INTERFACE, DeviceConfig::default()))
                .await
                .map_err(UserspaceError::StartTask)?
                .map_err(UserspaceError::Start)?;
        Ok(Self { _device: device })
    }

    /// Gives the device the key, port and peers in `wanted`, replacing the
    /// peers it had.
    pub(super) async fn configure(
        &self,
        key: &PrivateKey,
        wanted: &Wanted,
    ) -> Result<(), UserspaceError> {
        let request = set_request(key, wanted);
        let errno = tokio::time::timeout(ANSWER_TIMEOUT, send(&request))
            .await
            .map_err(|_| UserspaceError::Timeout)?
            .map_err(UserspaceError::Socket)?;
        match errno.as_deref() {
            Some("0") => Ok(()),
            other => Err(UserspaceError::Refused(other.unwrap_or("none").to_owned())),
        }
    }
}

/// Sends `request` and returns the `errno` the device answered with.
async fn send(request: &str) -> io::Result<Option<String>> {
    let mut stream = UnixStream::connect(format!("{SOCKET_DIR}/{INTERFACE}.sock")).await?;
    stream.write_all(request.as_bytes()).await?;
    let mut lines = BufReader::new(stream).lines();
    let mut errno = None;
    while let Some(line) = lines.next_line().await? {
        if line.is_empty() {
            break;
        }
        if let Some(value) = line.strip_prefix("errno=") {
            errno = Some(value.to_owned());
        }
    }
    Ok(errno)
}

/// A `set=1` request in WireGuard's cross-platform userspace protocol,
/// ended by its blank line.
fn set_request(key: &PrivateKey, wanted: &Wanted) -> String {
    let mut out = String::from("set=1\n");
    // Writing to a String can't fail.
    let _ = writeln!(out, "private_key={}", hex(&key.to_bytes()));
    let _ = writeln!(out, "listen_port={}", wanted.listen_port);
    out.push_str("replace_peers=true\n");
    for peer in &wanted.peers {
        let _ = writeln!(out, "public_key={}", hex(&peer.public_key));
        // Always set, so a key Meridian stopped sending is cleared to zero.
        let _ = writeln!(
            out,
            "preshared_key={}",
            hex(&peer.preshared_key.unwrap_or_default())
        );
        if let Some(endpoint) = peer.endpoint {
            let _ = writeln!(out, "endpoint={endpoint}");
        }
        let _ = writeln!(out, "persistent_keepalive_interval={KEEPALIVE_SECS}");
        out.push_str("replace_allowed_ips=true\n");
        for net in &peer.allowed_ips {
            let _ = writeln!(out, "allowed_ip={net}");
        }
    }
    out.push('\n');
    out
}

fn hex(bytes: &[u8; 32]) -> String {
    bytes
        .iter()
        .fold(String::with_capacity(64), |mut out, byte| {
            let _ = write!(out, "{byte:02x}");
            out
        })
}
