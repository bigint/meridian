//! The node's two endpoints on Meridian: the desired state it polls, and
//! the reports it sends back.

use std::time::Duration;

use meridian_proto::node::{DESIRED_PATH, Desired, MAX_DESIRED_BYTES, REPORTS_PATH, Report, etag};
use reqwest::header::{IF_NONE_MATCH, RETRY_AFTER};
use reqwest::{Method, Response, StatusCode};

use crate::meridian::{Meridian, MeridianError};

/// How much of a refusal's body goes in the error.
const MAX_REFUSAL_BYTES: usize = 200;
/// The longest pause a 429 may ask for: a wrong header can't stop reports
/// for longer.
const MAX_RETRY_AFTER: Duration = Duration::from_secs(300);

#[derive(Debug, thiserror::Error)]
pub enum DesiredError {
    #[error(transparent)]
    Meridian(#[from] MeridianError),
    #[error("GET {DESIRED_PATH}: read body")]
    Read(#[source] reqwest::Error),
    #[error("GET {DESIRED_PATH}: response over {MAX_DESIRED_BYTES} bytes")]
    TooLarge,
    #[error("GET {DESIRED_PATH}: decode")]
    Decode(#[source] serde_json::Error),
}

#[derive(Debug, thiserror::Error)]
pub enum ReportError {
    #[error(transparent)]
    Meridian(#[from] MeridianError),
    /// Meridian refused the report as invalid: sending it again can never
    /// work.
    #[error("POST {REPORTS_PATH}: status {status}: {message}")]
    Rejected { status: u16, message: String },
    /// Meridian wants no report for this long.
    #[error("POST {REPORTS_PATH}: status 429, retry after {}s", after.as_secs())]
    RetryAfter { after: Duration },
}

/// [`Meridian`] with the node's endpoints.
#[derive(Debug, Clone)]
pub struct NodeApi {
    meridian: Meridian,
}

impl NodeApi {
    pub fn new(meridian: Meridian) -> Self {
        Self { meridian }
    }

    /// The desired state, unless it is still the one at `revision` (a 304).
    pub async fn desired(&self, revision: Option<&str>) -> Result<Option<Desired>, DesiredError> {
        let mut request = self.meridian.request(Method::GET, DESIRED_PATH)?;
        if let Some(revision) = revision {
            request = request.header(IF_NONE_MATCH, etag(revision));
        }
        let response = send(request, Method::GET, DESIRED_PATH).await?;
        if response.status() == StatusCode::NOT_MODIFIED {
            return Ok(None);
        }
        let response = success(response, Method::GET, DESIRED_PATH)?;
        let body = read_limited(response, MAX_DESIRED_BYTES).await?;
        serde_json::from_slice(&body)
            .map(Some)
            .map_err(DesiredError::Decode)
    }

    /// Sends `report`.
    pub async fn report(&self, report: &Report) -> Result<(), ReportError> {
        let request = self
            .meridian
            .request(Method::POST, REPORTS_PATH)?
            .json(report);
        let response = send(request, Method::POST, REPORTS_PATH).await?;
        let status = response.status();
        if status == StatusCode::TOO_MANY_REQUESTS {
            let after = response
                .headers()
                .get(RETRY_AFTER)
                .and_then(|value| value.to_str().ok())
                .and_then(|value| value.trim().parse::<u64>().ok())
                .filter(|&secs| secs > 0);
            if let Some(secs) = after {
                return Err(ReportError::RetryAfter {
                    after: Duration::from_secs(secs).min(MAX_RETRY_AFTER),
                });
            }
        }
        if matches!(
            status,
            StatusCode::BAD_REQUEST
                | StatusCode::PAYLOAD_TOO_LARGE
                | StatusCode::UNPROCESSABLE_ENTITY
        ) {
            // The refusal's reason, when it can be read: the status alone
            // still says enough.
            let body = head(response, MAX_REFUSAL_BYTES * 4).await;
            let message = String::from_utf8_lossy(&body);
            return Err(ReportError::Rejected {
                status: status.as_u16(),
                message: cut(message.trim(), MAX_REFUSAL_BYTES).trim().to_owned(),
            });
        }
        success(response, Method::POST, REPORTS_PATH)?;
        Ok(())
    }
}

async fn send(
    request: reqwest::RequestBuilder,
    method: Method,
    path: &str,
) -> Result<Response, MeridianError> {
    request.send().await.map_err(|source| MeridianError::Send {
        method,
        path: path.to_owned(),
        source,
    })
}

fn success(response: Response, method: Method, path: &str) -> Result<Response, MeridianError> {
    if response.status().is_success() {
        return Ok(response);
    }
    Err(MeridianError::Status {
        method,
        path: path.to_owned(),
        status: response.status().as_u16(),
    })
}

/// The body, failing once it passes `limit` bytes.
async fn read_limited(mut response: Response, limit: usize) -> Result<Vec<u8>, DesiredError> {
    let mut body = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(DesiredError::Read)? {
        if body.len() + chunk.len() > limit {
            return Err(DesiredError::TooLarge);
        }
        body.extend_from_slice(&chunk);
    }
    Ok(body)
}

/// About the first `limit` bytes of the body, or what arrived before it
/// failed: enough for a refusal's reason without reading all of it.
async fn head(mut response: Response, limit: usize) -> Vec<u8> {
    let mut body = Vec::new();
    while body.len() < limit {
        match response.chunk().await {
            Ok(Some(chunk)) => body.extend_from_slice(&chunk),
            Ok(None) | Err(_) => break,
        }
    }
    body
}

/// `text` cut to at most `limit` bytes, between characters.
pub fn cut(text: &str, limit: usize) -> &str {
    if text.len() <= limit {
        return text;
    }
    let mut end = limit;
    while !text.is_char_boundary(end) {
        end -= 1;
    }
    &text[..end]
}
