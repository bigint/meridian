//! The host's Docker Engine: one connection, which `meridian-node`'s
//! deploys and its agent share. Each keeps its own calls and timeouts on
//! top of it: the deploys' in `node::docker`, the agent's reads in
//! `agent::docker`.

use bollard::errors::Error as BollardError;

/// The host's Docker socket, which the installer mounts.
const SOCKET: &str = "/var/run/docker.sock";

/// Docker couldn't be reached.
#[derive(Debug, thiserror::Error)]
#[error("connect to Docker at unix://{SOCKET}")]
pub struct ConnectError(#[source] BollardError);

/// Connects to the host's Docker socket and settles on the API version both
/// sides speak: daemons refuse a version above their own, and new ones any
/// below 1.44. The client is cheap to clone; each user sets its own timeout
/// on its clone.
pub async fn connect() -> Result<bollard::Docker, ConnectError> {
    // Each user replaces this with its own.
    let timeout = 120;
    let docker = bollard::Docker::connect_with_unix(SOCKET, timeout, bollard::API_DEFAULT_VERSION)
        .map_err(ConnectError)?;
    docker.negotiate_version().await.map_err(ConnectError)
}

/// A container id cut to Docker's short form, as the docker CLI shows it,
/// for messages and log lines.
pub fn short(id: &str) -> &str {
    id.get(..12).unwrap_or(id)
}
