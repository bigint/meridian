use bollard::errors::Error as BollardError;

pub const SOCKET: &str = "/var/run/docker.sock";

#[derive(Debug, thiserror::Error)]
#[error("connect to Docker at unix://{SOCKET}")]
pub struct ConnectError(#[source] BollardError);

/// Settles on a shared API version: daemons refuse one above their own, and new ones any below 1.44.
pub async fn connect() -> Result<bollard::Docker, ConnectError> {
    // Each user replaces this with its own.
    let timeout = 120;
    let docker = bollard::Docker::connect_with_unix(SOCKET, timeout, bollard::API_DEFAULT_VERSION)
        .map_err(ConnectError)?;
    docker.negotiate_version().await.map_err(ConnectError)
}

pub fn short(id: &str) -> &str {
    id.get(..12).unwrap_or(id)
}
