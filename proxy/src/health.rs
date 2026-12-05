//! Health checks: a new target must answer before traffic switches to it.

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

/// No single attempt waits longer than this, so a backend that accepts and
/// never answers can't stall the loop.
const REQUEST_TIMEOUT: Duration = Duration::from_secs(5);

/// What a health check asks of a target.
#[derive(Debug, Clone)]
pub enum Probe {
    /// That it takes a TCP connection at this `host:port`: an app that
    /// names no health path is healthy once it listens, whatever it answers.
    Connect(String),
    /// That a GET of `uri`, sent as a request for `host`, the service's own
    /// name, answers 2xx or 3xx. An app that checks the Host it is asked
    /// for, as Django does, refuses a request for the target's address.
    Get { uri: Uri, host: String },
}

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

    /// One try of `probe`, bounded by `limit`: `Ok` when it passes, else
    /// what went wrong.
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

/// A target that never answered healthy in time, with the last failure.
#[derive(Debug, thiserror::Error)]
#[error("unhealthy after {}: {last}", format_duration(*.timeout))]
pub struct HealthError {
    pub timeout: Duration,
    pub last: String,
}

/// Tries `probe` every `interval` until it passes, or `timeout` passes.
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
