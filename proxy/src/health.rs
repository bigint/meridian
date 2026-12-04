//! Health checks: a new target must answer before traffic switches to it.

use std::time::Duration;

use bytes::Bytes;
use http::{Request, Uri};
use http_body_util::Empty;
use hyper_util::client::legacy::Client;
use hyper_util::client::legacy::connect::HttpConnector;
use hyper_util::rt::TokioExecutor;
use tokio::time::Instant;

use meridian_proto::duration::format_duration;
use meridian_proto::runtime::report;

/// No single attempt waits longer than this, so a backend that accepts and
/// never answers can't stall the loop.
const REQUEST_TIMEOUT: Duration = Duration::from_secs(5);

/// The client health checks use. It never follows redirects: a 3xx counts as
/// healthy, wherever it points. It keeps no idle connections: checks are a
/// second apart, and a pooled one would stay open, unreaped, for as long as
/// its container runs.
#[derive(Debug, Clone)]
pub struct HealthClient(Client<HttpConnector, Empty<Bytes>>);

impl HealthClient {
    pub fn new() -> Self {
        let mut connector = HttpConnector::new();
        connector.set_nodelay(true);
        Self(
            Client::builder(TokioExecutor::new())
                .pool_max_idle_per_host(0)
                .build(connector),
        )
    }

    /// One GET of `uri`, bounded by `limit`: `Ok` on a 2xx or 3xx, else what
    /// went wrong.
    async fn attempt(&self, uri: &Uri, limit: Duration) -> Result<(), String> {
        let request = Request::get(uri.clone())
            .body(Empty::new())
            .map_err(|err| report(&err))?;
        let limit = limit.min(REQUEST_TIMEOUT);
        match tokio::time::timeout(limit, self.0.request(request)).await {
            Err(_) => Err(format!("no answer within {}", format_duration(limit))),
            Ok(Err(err)) => Err(report(&err)),
            Ok(Ok(response)) => {
                let status = response.status();
                if status.is_success() || status.is_redirection() {
                    Ok(())
                } else {
                    Err(format!("status {}", status.as_u16()))
                }
            }
        }
    }
}

impl Default for HealthClient {
    fn default() -> Self {
        Self::new()
    }
}

/// A target that never answered healthy in time, with the last failure.
#[derive(Debug, thiserror::Error)]
#[error("unhealthy after {}: {last}", format_duration(*.timeout))]
pub struct HealthError {
    pub timeout: Duration,
    pub last: String,
}

/// Polls `url` every `interval` until it answers 2xx or 3xx, or `timeout`
/// passes. Each attempt gets `min(interval * 5, remaining)`.
pub async fn wait_healthy(
    client: &HealthClient,
    url: &str,
    interval: Duration,
    timeout: Duration,
) -> Result<(), HealthError> {
    let uri: Uri = url.parse().map_err(|err| HealthError {
        timeout,
        last: format!("invalid health URL {url:?}: {err}"),
    })?;
    // A timeout too long to add to now never passes.
    let deadline = Instant::now().checked_add(timeout);
    let remaining = || {
        deadline.map_or(Duration::MAX, |d| {
            d.saturating_duration_since(Instant::now())
        })
    };

    let mut last = String::from("no attempt made");
    loop {
        let left = remaining();
        if left.is_zero() {
            return Err(HealthError { timeout, last });
        }
        match client
            .attempt(&uri, interval.saturating_mul(5).min(left))
            .await
        {
            Ok(()) => return Ok(()),
            Err(why) => last = why,
        }
        tokio::time::sleep(interval.min(remaining())).await;
    }
}
