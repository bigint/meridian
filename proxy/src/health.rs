use std::time::Duration;

use bytes::Bytes;
use http::{Request, Uri, header};
use http_body_util::Empty;
use hyper_util::client::legacy::Client;
use hyper_util::client::legacy::connect::HttpConnector;
use hyper_util::rt::TokioExecutor;
use tokio::net::TcpStream;
use tokio::time::Instant;

use meridian_proto::duration::format_duration;
use meridian_proto::runtime::report;

/// So a backend that accepts and never answers can't stall the loop.
const REQUEST_TIMEOUT: Duration = Duration::from_secs(5);

#[derive(Debug, Clone)]
pub enum Probe {
    /// An app with no health path is healthy once it listens, whatever it answers.
    Connect(String),
    /// Sent as a request for the service's host: apps like Django refuse one for the target's address.
    Get { uri: Uri, host: String },
}

/// No redirects (any 3xx is healthy) and no idle pool, which would never be reaped.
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

    async fn attempt(&self, probe: &Probe, limit: Duration) -> Result<(), String> {
        let limit = limit.min(REQUEST_TIMEOUT);
        match probe {
            Probe::Connect(addr) => {
                match tokio::time::timeout(limit, TcpStream::connect(addr)).await {
                    Err(_) => Err(format!("no connection within {}", format_duration(limit))),
                    Ok(Err(err)) => Err(report(&err)),
                    Ok(Ok(_)) => Ok(()),
                }
            }
            Probe::Get { uri, host } => {
                let request = Request::get(uri.clone())
                    .header(header::HOST, host)
                    .body(Empty::new())
                    .map_err(|err| report(&err))?;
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
    }
}

impl Default for HealthClient {
    fn default() -> Self {
        Self::new()
    }
}

#[derive(Debug, thiserror::Error)]
#[error("unhealthy after {}: {last}", format_duration(*.timeout))]
pub struct HealthError {
    pub timeout: Duration,
    pub last: String,
}

/// Each attempt gets `min(interval * 5, remaining)`.
pub async fn wait_healthy(
    client: &HealthClient,
    probe: &Probe,
    interval: Duration,
    timeout: Duration,
) -> Result<(), HealthError> {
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
            .attempt(probe, interval.saturating_mul(5).min(left))
            .await
        {
            Ok(()) => return Ok(()),
            Err(why) => last = why,
        }
        tokio::time::sleep(interval.min(remaining())).await;
    }
}
