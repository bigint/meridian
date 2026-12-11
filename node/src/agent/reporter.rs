use std::time::Duration;

use meridian_proto::agent::snapshot::{INTERVAL, SNAPSHOTS_PATH};
use meridian_proto::runtime::report;
use reqwest::header::{CONTENT_TYPE, RETRY_AFTER};
use reqwest::{Method, StatusCode};
use tokio_util::sync::CancellationToken;
use url::Url;

use crate::agent::collect::Collection;
use crate::agent::config::Config;
use crate::agent::snapshot::{self, SnapshotError};
use crate::backoff::{MAX_BACKOFF, backoff, retry_after};
use crate::docker::Engine;
use crate::meridian::{self, Meridian, MeridianError, read_answer, refusal_reason};
use crate::node::user_agent;
use crate::version;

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
    docker: Engine,
    meridian: Meridian,
    endpoint: Url,
    collection: Collection,
}

impl Reporter {
    pub fn new(
        config: Config,
        server: &meridian::Config,
        docker: Engine,
        collection: Collection,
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
            let delay = delay_after(result.err().as_ref(), failures);
            tokio::select! {
                () = shutdown.cancelled() => return,
                () = tokio::time::sleep(delay) => {}
            }
        }
    }

    async fn tick(&self) -> Result<(), TickError> {
        let health = self.collection.health().await;
        let body = snapshot::take(&self.docker, &self.config, version(), health).await?;
        self.post(body).await
    }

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

/// After a 429, waits `Retry-After` plus up to 20%, so a fleet told the same wait doesn't return at once.
fn delay_after(err: Option<&TickError>, failures: u32) -> Duration {
    let delay = backoff(INTERVAL, MAX_BACKOFF, failures);
    match err {
        Some(TickError::Busy { after, .. }) => delay.max(
            after
                .mul_f64(1.0 + 0.2 * rand::random::<f64>())
                .min(MAX_BACKOFF),
        ),
        _ => delay,
    }
}
