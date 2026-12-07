//! The Docker Engine API, as the agent uses it: it only ever reads, on the
//! connection it shares with the rest of meridian-node. Docker's answers are
//! reduced at once to the few fields the agent reports.

mod logs;
mod stats;

use std::collections::HashMap;
use std::time::Duration;

use bollard::errors::Error as BollardError;
use bollard::models::{ContainerInspectResponse, ContainerSummary};
use bollard::query_parameters::{ListContainersOptionsBuilder, StatsOptionsBuilder};
use futures_util::{Stream, StreamExt as _};
use tokio::time::timeout;

pub use logs::{Line, LogError, LogReader, LogsFrom, fit_message};
pub use stats::{Counters, round_to};

/// How long a one-shot call may take, and a stream to answer.
pub const DOCKER_TIMEOUT: Duration = Duration::from_secs(10);

/// The Docker client. Cheap to clone.
#[derive(Debug, Clone)]
pub struct Docker {
    api: bollard::Docker,
}

#[derive(Debug, thiserror::Error)]
pub enum DockerError {
    /// 404: the container is gone, or never was.
    #[error("not found")]
    NotFound,
    #[error("Docker didn't answer within {}s", DOCKER_TIMEOUT.as_secs())]
    Timeout,
    #[error("Docker")]
    Api(#[source] BollardError),
}

impl From<BollardError> for DockerError {
    fn from(err: BollardError) -> Self {
        match err {
            BollardError::DockerResponseServerError {
                status_code: 404, ..
            } => Self::NotFound,
            BollardError::RequestTimeoutError => Self::Timeout,
            err => Self::Api(err),
        }
    }
}

/// A container as the list shows it: enough to decide what to inspect or
/// follow.
#[derive(Debug)]
pub struct Listed {
    /// The full id.
    pub id: String,
    pub labels: HashMap<String, String>,
    /// `running`, `exited` and so on.
    pub state: String,
}

/// Whether a time Docker wrote is one: not blank, nor Docker's zero time,
/// which it writes for a container that never started or stopped.
fn is_set(at: &str) -> bool {
    !at.is_empty() && !at.starts_with("0001-01-01")
}

/// A container as inspect shows it: only the fields the agent reports.
#[derive(Debug)]
pub struct Inspected {
    pub id: String,
    pub name: String,
    pub image: String,
    pub labels: HashMap<String, String>,
    pub status: String,
    /// Docker's health status; none without a health check.
    pub health: Option<String>,
    /// RFC 3339 as Docker wrote it; none when it never started.
    pub started_at: Option<String>,
    /// The previous run's end, while running.
    pub finished_at: Option<String>,
    nano_cpus: i64,
    cpu_quota: i64,
    cpu_period: i64,
}

impl Inspected {
    /// The CPU limit in cores, 0 when unlimited: `--cpus` sets `NanoCpus`,
    /// `--cpu-quota` and `--cpu-period` the other two.
    #[expect(
        clippy::cast_precision_loss,
        reason = "CPU limits are far below 2^52 nanocores"
    )]
    pub fn cpu_limit(&self) -> f64 {
        if self.nano_cpus > 0 {
            round_to(self.nano_cpus as f64 / 1e9, 3)
        } else if self.cpu_quota > 0 && self.cpu_period > 0 {
            round_to(self.cpu_quota as f64 / self.cpu_period as f64, 3)
        } else {
            0.0
        }
    }
}

impl Docker {
    /// The agent's reads on the shared connection. Its timeout bounds
    /// the time to the response headers, which is also what a stream may
    /// take to start.
    pub fn new(api: bollard::Docker) -> Self {
        Self {
            api: api.with_timeout(DOCKER_TIMEOUT),
        }
    }

    /// Every container, running or not.
    pub async fn list(&self) -> Result<Vec<Listed>, DockerError> {
        let options = ListContainersOptionsBuilder::new().all(true).build();
        let listed = timeout(DOCKER_TIMEOUT, self.api.list_containers(Some(options)))
            .await
            .map_err(|_| DockerError::Timeout)??;
        Ok(listed.into_iter().map(Listed::from).collect())
    }

    /// One container, by its id, a unique prefix of it, or its name.
    pub async fn inspect(&self, id: &str) -> Result<Inspected, DockerError> {
        let inspected = timeout(DOCKER_TIMEOUT, self.api.inspect_container(id, None))
            .await
            .map_err(|_| DockerError::Timeout)??;
        Ok(Inspected::from(inspected))
    }

    /// The container's stats, a sample a second, until it stops. A sample
    /// without a time (a stopped container's last) is `None`.
    pub fn stats(
        &self,
        id: &str,
    ) -> impl Stream<Item = Result<Option<Counters>, DockerError>> + Send + 'static {
        let options = StatsOptionsBuilder::new()
            .stream(true)
            .one_shot(false)
            .build();
        self.api
            .stats(id, Some(options))
            .map(|sample| sample.map(Counters::of).map_err(DockerError::from))
    }

    /// One stats sample, taken now, without the second Docker would wait a
    /// stream's first rates for. `None` for a container that isn't running.
    pub async fn stats_once(&self, id: &str) -> Result<Option<Counters>, DockerError> {
        let options = StatsOptionsBuilder::new()
            .stream(false)
            .one_shot(true)
            .build();
        let mut samples = std::pin::pin!(self.api.stats(id, Some(options)));
        let sample = timeout(DOCKER_TIMEOUT, samples.next())
            .await
            .map_err(|_| DockerError::Timeout)?;
        match sample {
            Some(sample) => Ok(Counters::of(sample?)),
            None => Ok(None),
        }
    }

    /// The container's log lines, from where `from` says; with `follow`,
    /// every new one too until Docker ends the stream.
    pub fn logs(&self, id: &str, follow: bool, from: LogsFrom) -> LogReader {
        LogReader::open(&self.api, id, follow, from)
    }
}

impl From<ContainerSummary> for Listed {
    fn from(c: ContainerSummary) -> Self {
        Self {
            id: c.id.unwrap_or_default(),
            labels: c.labels.unwrap_or_default(),
            state: c.state.map_or_default(|state| state.to_string()),
        }
    }
}

impl From<ContainerInspectResponse> for Inspected {
    fn from(c: ContainerInspectResponse) -> Self {
        let config = c.config.unwrap_or_default();
        let host = c.host_config.unwrap_or_default();
        let state = c.state.unwrap_or_default();
        Self {
            id: c.id.unwrap_or_default(),
            name: c
                .name
                .map_or_default(|name| name.trim_start_matches('/').to_owned()),
            image: config.image.unwrap_or_default(),
            labels: config.labels.unwrap_or_default(),
            status: state.status.map_or_default(|status| status.to_string()),
            health: state
                .health
                .and_then(|health| health.status)
                .map(|status| status.to_string())
                .filter(|status| !status.is_empty()),
            started_at: state.started_at.filter(|at| is_set(at)),
            finished_at: state.finished_at.filter(|at| is_set(at)),
            nano_cpus: host.nano_cpus.unwrap_or_default(),
            cpu_quota: host.cpu_quota.unwrap_or_default(),
            cpu_period: host.cpu_period.unwrap_or_default(),
        }
    }
}
