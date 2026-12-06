//! The snapshot loop: one snapshot at once, then one per jittered interval,
//! backing off while Meridian can't be reached.

use std::collections::BTreeMap;
use std::time::Duration;

use meridian_proto::agent::snapshot::{MAX_SNAPSHOT_BYTES, SNAPSHOTS_PATH};
use meridian_proto::agent::telemetry::{SourceHealth, Table};
use meridian_proto::runtime::report;
use reqwest::header::{CONTENT_TYPE, RETRY_AFTER};
use reqwest::{Method, StatusCode};
use tokio_util::sync::CancellationToken;
use url::Url;

use crate::agent::collect::Collection;
use crate::agent::config::Config;
use crate::agent::docker::Docker;
use crate::agent::snapshot::{self, Encoded, SnapshotError};
use crate::backoff::{MAX_BACKOFF, next_delay, retry_after, unit};
use crate::meridian::{self, Meridian, MeridianError, read_answer, refusal_reason};
use crate::node::user_agent;
use crate::version;

/// One snapshot, taken and posted, may take this long.
const TICK_TIMEOUT: Duration = Duration::from_secs(30);
const POST_TIMEOUT: Duration = Duration::from_secs(15);

#[derive(Debug, thiserror::Error)]
pub enum TickError {
    #[error("snapshot")]
    Snapshot(#[from] SnapshotError),
    #[error("post snapshot")]
    Send(#[source] reqwest::Error),
    #[error("post snapshot: Meridian answered {status}{}", if reason.is_empty() { String::new() } else { format!(": {reason}") })]
    Status { status: StatusCode, reason: String },
    #[error("post snapshot: unexpected status {status} (retry after {}s)", after.as_secs())]
    Busy { status: StatusCode, after: Duration },
    #[error("no snapshot within {}s", TICK_TIMEOUT.as_secs())]
    Timeout,
}

pub struct Reporter {
    config: Config,
    docker: Docker,
    meridian: Meridian,
    endpoint: Url,
    /// None with `MERIDIAN_LOGS` off: then the agent never collects.
    collection: Option<Collection>,
}

impl Reporter {
    pub fn new(
        config: Config,
        server: &meridian::Config,
        docker: Docker,
        collection: Option<Collection>,
    ) -> Result<Self, MeridianError> {
        let meridian = Meridian::new(server, &user_agent(), Some(POST_TIMEOUT))?;
        let endpoint = meridian.url(SNAPSHOTS_PATH)?;
        Ok(Self {
            config,
            docker,
            meridian,
            endpoint,
            collection,
        })
    }

    /// Sends a snapshot now, then once per jittered interval, backing off
    /// exponentially while sends fail, until `shutdown`.
    pub async fn run(self, shutdown: CancellationToken) {
        let mut failures = 0u32;
        loop {
            let result = tokio::select! {
                () = shutdown.cancelled() => return,
                result = tokio::time::timeout(TICK_TIMEOUT, self.tick()) => {
                    result.unwrap_or(Err(TickError::Timeout))
                }
            };
            match &result {
                Ok(()) => {
                    if failures > 0 {
                        tracing::info!(after_failures = failures, "snapshot delivered");
                    }
                    failures = 0;
                }
                Err(err) => {
                    failures = failures.saturating_add(1);
                    tracing::warn!(
                        error = report(err),
                        consecutive_failures = failures,
                        "snapshot failed"
                    );
                }
            }
            let delay = self.delay_after(result.err().as_ref(), failures);
            tokio::select! {
                () = shutdown.cancelled() => return,
                () = tokio::time::sleep(delay) => {}
            }
        }
    }

    /// The jittered interval, doubled per failure; after a 429 never sooner
    /// than Meridian's `Retry-After`, jittered up to 20% later so a fleet
    /// told the same wait doesn't come back at once.
    fn delay_after(&self, err: Option<&TickError>, failures: u32) -> Duration {
        let delay = next_delay(self.config.interval, failures, unit());
        match err {
            Some(TickError::Busy { after, .. }) => {
                delay.max(after.mul_f64(1.0 + 0.2 * unit()).min(MAX_BACKOFF))
            }
            _ => delay,
        }
    }

    async fn tick(&self) -> Result<(), TickError> {
        let encoded = self.take().await?;
        self.post(encoded.body).await
    }

    async fn take(&self) -> Result<Encoded, SnapshotError> {
        let health = match &self.collection {
            Some(collection) => collection.health().await,
            None => BTreeMap::new(),
        };
        snapshot(&self.docker, &self.config, health).await
    }

    /// Posts one snapshot; any 2xx means Meridian took it.
    async fn post(&self, body: Vec<u8>) -> Result<(), TickError> {
        let response = self
            .meridian
            .request_to(Method::POST, self.endpoint.clone())
            .header(CONTENT_TYPE, "application/json")
            .body(body)
            .send()
            .await
            .map_err(TickError::Send)?;
        let status = response.status();
        let after = retry_after(
            response
                .headers()
                .get(RETRY_AFTER)
                .and_then(|value| value.to_str().ok()),
        );
        if status == StatusCode::TOO_MANY_REQUESTS {
            return Err(TickError::Busy { status, after });
        }
        if !status.is_success() {
            let reason = refusal_reason(&read_answer(response).await);
            return Err(TickError::Status { status, reason });
        }
        Ok(())
    }
}

/// One snapshot of `docker`'s containers, with each history source's
/// `health`.
pub async fn snapshot(
    docker: &Docker,
    config: &Config,
    health: BTreeMap<Table, SourceHealth>,
) -> Result<Encoded, SnapshotError> {
    let encoded = snapshot::take(docker, config, version(), health).await?;
    if encoded.truncated {
        tracing::warn!(
            limit_bytes = MAX_SNAPSHOT_BYTES,
            containers_total = encoded.containers,
            "snapshot truncated to fit payload cap"
        );
    }
    Ok(encoded)
}
