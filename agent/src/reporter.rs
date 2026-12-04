//! The snapshot loop: one snapshot at once, then one per jittered interval,
//! backing off while Meridian can't be reached. Meridian's answer to each
//! says whether to collect telemetry.

use std::collections::BTreeMap;
use std::time::Duration;

use meridian_proto::agent::snapshot::{SNAPSHOTS_PATH, SnapshotAnswer};
use reqwest::StatusCode;
use reqwest::header::{CONTENT_TYPE, RETRY_AFTER};
use tokio_util::sync::CancellationToken;

use crate::VERSION;
use crate::backoff::{MAX_BACKOFF, next_delay, retry_after, unit};
use crate::collect::Collection;
use crate::config::Config;
use crate::docker::Docker;
use crate::http::{self, ClientError, read_answer};
use crate::report::report;
use crate::snapshot::{self, Encoded, SnapshotError};

/// One snapshot, taken and posted, may take this long.
const TICK_TIMEOUT: Duration = Duration::from_secs(30);
const POST_TIMEOUT: Duration = Duration::from_secs(15);

#[derive(Debug, thiserror::Error)]
pub enum TickError {
    #[error("snapshot")]
    Snapshot(#[from] SnapshotError),
    #[error("post snapshot")]
    Send(#[source] reqwest::Error),
    #[error("post snapshot: unexpected status {0}")]
    Status(StatusCode),
    #[error("post snapshot: unexpected status {status} (retry after {}s)", after.as_secs())]
    Busy { status: StatusCode, after: Duration },
    #[error("no snapshot within {}s", TICK_TIMEOUT.as_secs())]
    Timeout,
}

pub struct Reporter {
    config: Config,
    docker: Docker,
    client: reqwest::Client,
    endpoint: String,
    /// None with `MERIDIAN_LOGS` off: then the agent never collects.
    collection: Option<Collection>,
}

impl Reporter {
    pub fn new(
        config: Config,
        docker: Docker,
        collection: Option<Collection>,
    ) -> Result<Self, ClientError> {
        let client = http::client(config.pin, POST_TIMEOUT)?;
        let endpoint = format!("{}{SNAPSHOTS_PATH}", config.url);
        Ok(Self {
            config,
            docker,
            client,
            endpoint,
            collection,
        })
    }

    /// One snapshot, for `--print`.
    pub async fn snapshot(&self) -> Result<Vec<u8>, SnapshotError> {
        Ok(self.take().await?.body)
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
        let collect = self.post(encoded.body).await?;
        if let Some(collection) = &self.collection {
            collection.want(collect);
        }
        Ok(())
    }

    async fn take(&self) -> Result<Encoded, SnapshotError> {
        let health = match &self.collection {
            Some(collection) if collection.collecting() => collection.health().await,
            _ => BTreeMap::new(),
        };
        let encoded = snapshot::take(&self.docker, &self.config, VERSION, health).await?;
        if encoded.truncated {
            tracing::warn!(
                limit_bytes = meridian_proto::agent::snapshot::MAX_SNAPSHOT_BYTES,
                containers_total = encoded.containers,
                "snapshot truncated to fit payload cap"
            );
        }
        Ok(encoded)
    }

    /// Posts one snapshot and reports whether Meridian's answer asks the
    /// agent to collect: a 2xx whose body is `{"collect": true}`. An empty
    /// answer, or any other, means no.
    async fn post(&self, body: Vec<u8>) -> Result<bool, TickError> {
        let response = self
            .client
            .post(&self.endpoint)
            .bearer_auth(&self.config.token)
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
        let answer = read_answer(response).await;
        if status == StatusCode::TOO_MANY_REQUESTS {
            return Err(TickError::Busy { status, after });
        }
        if !status.is_success() {
            return Err(TickError::Status(status));
        }
        Ok(
            serde_json::from_slice::<SnapshotAnswer>(answer.trim_ascii())
                .is_ok_and(|answer| answer.collect),
        )
    }
}
