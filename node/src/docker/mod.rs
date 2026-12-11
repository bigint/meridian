//! The node's and the agent's one way to Docker.

mod archive;
mod container;
mod image;
mod logs;
mod network;
mod stats;
mod volume;

use std::time::Duration;

use bollard::Docker;
use bollard::errors::Error as BollardError;
use bollard::query_parameters::StatsOptionsBuilder;
use futures_util::{Stream, StreamExt as _};

pub use self::container::{Details, Health, Limits, Restart, Spec, State, Summary, Swap};
pub use self::image::ImageRef;
pub use self::logs::{Line, LogError, LogReader, LogsFrom};
pub use self::network::last_host;
pub use self::stats::{Counters, round_to};

pub const SOCKET: &str = "/var/run/docker.sock";
// A pull's stream isn't bounded by it, only the wait for its first answer.
const CALL_TIMEOUT: Duration = Duration::from_secs(120);

#[derive(Debug, thiserror::Error)]
#[error("connect to Docker at unix://{SOCKET}")]
pub struct ConnectError(#[source] BollardError);

#[derive(Debug, thiserror::Error)]
pub enum DockerError {
    #[error("{action}")]
    Api {
        action: String,
        #[source]
        source: BollardError,
    },
    #[error("create {name}: the name is taken")]
    NameTaken { name: String },
    #[error("network {name} is on {have}, not {want}: remove it, with its containers, to move it")]
    NetworkSubnet {
        name: String,
        have: String,
        want: String,
    },
    #[error("volume {name} is in use by a container")]
    VolumeInUse { name: String },
    #[error("{action}: no answer within {after:?}")]
    TimedOut { action: String, after: Duration },
    #[error("{action}: interrupted")]
    Cancelled { action: String },
    #[error("{action}")]
    Socket {
        action: String,
        #[source]
        source: std::io::Error,
    },
    #[error("{action}: Docker answered {answer}")]
    Answer { action: String, answer: String },
}

impl DockerError {
    /// Docker answered 404: the container, or what was asked of it, is gone.
    pub fn not_found(&self) -> bool {
        matches!(self, Self::Api { source, .. } if status(source) == Some(404))
    }
}

fn api(action: impl Into<String>, source: BollardError) -> DockerError {
    DockerError::Api {
        action: action.into(),
        source,
    }
}

fn status(err: &BollardError) -> Option<u16> {
    match err {
        BollardError::DockerResponseServerError { status_code, .. } => Some(*status_code),
        _ => None,
    }
}

#[derive(Debug, Clone)]
pub struct Engine {
    docker: Docker,
}

/// Settles on a shared API version: daemons refuse one above their own, and new ones any below 1.44.
pub async fn connect() -> Result<Engine, ConnectError> {
    let docker =
        Docker::connect_with_unix(SOCKET, CALL_TIMEOUT.as_secs(), bollard::API_DEFAULT_VERSION)
            .map_err(ConnectError)?;
    let docker = docker.negotiate_version().await.map_err(ConnectError)?;
    Ok(Engine { docker })
}

impl Engine {
    /// The same Docker, with calls that wait at most `timeout` for an answer; for a stream, for
    /// its start.
    #[must_use]
    pub fn with_timeout(&self, timeout: Duration) -> Self {
        Self {
            docker: self.docker.clone().with_timeout(timeout),
        }
    }

    // Fewer than the host's in an LXC or under a CPU set.
    pub async fn cpus(&self) -> Result<Option<i64>, DockerError> {
        let info = self.docker.info().await.map_err(|err| api("info", err))?;
        Ok(info.ncpu.filter(|&cpus| cpus > 0))
    }

    pub fn stats(
        &self,
        id: &str,
    ) -> impl Stream<Item = Result<Option<Counters>, DockerError>> + Send + 'static {
        let options = StatsOptionsBuilder::new()
            .stream(true)
            .one_shot(false)
            .build();
        let action = format!("stats {}", short(id));
        self.docker
            .stats(id, Some(options))
            .map(move |sample| sample.map(Counters::of).map_err(|err| api(&action, err)))
    }

    /// Skips the second Docker would wait for a stream's first rates; none for a container gone.
    pub async fn stats_once(&self, id: &str) -> Result<Option<Counters>, DockerError> {
        let options = StatsOptionsBuilder::new()
            .stream(false)
            .one_shot(true)
            .build();
        let mut samples = std::pin::pin!(self.docker.stats(id, Some(options)));
        match samples.next().await {
            Some(Ok(sample)) => Ok(Counters::of(sample)),
            Some(Err(err)) if status(&err) == Some(404) => Ok(None),
            Some(Err(err)) => Err(api(format!("stats {}", short(id)), err)),
            None => Ok(None),
        }
    }

    pub fn logs(&self, id: &str, follow: bool, from: LogsFrom) -> LogReader {
        LogReader::open(&self.docker, id, follow, from)
    }
}

pub fn short(id: &str) -> &str {
    id.get(..12).unwrap_or(id)
}
