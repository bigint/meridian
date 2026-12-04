//! The node's two endpoints on Meridian: the desired state it polls, and
//! the reports it sends back.

use std::time::Duration;

use meridian_proto::node::{DESIRED_PATH, Desired, MAX_DESIRED_BYTES, REPORTS_PATH, Report, etag};
use reqwest::header::{IF_NONE_MATCH, RETRY_AFTER};
use reqwest::{Method, Response, StatusCode};

use crate::backoff::retry_after;
use crate::meridian::{BodyEnd, Meridian, MeridianError, read_answer, read_body, refusal_reason};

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
        let body = match read_body(response, MAX_DESIRED_BYTES).await {
            (body, BodyEnd::Complete) => body,
            (_, BodyEnd::Cut) => return Err(DesiredError::TooLarge),
            (_, BodyEnd::Broke(err)) => return Err(DesiredError::Read(err)),
        };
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
            // A wrong header can't stop reports for longer than the most
            // any backoff waits.
            let after = retry_after(
                response
                    .headers()
                    .get(RETRY_AFTER)
                    .and_then(|value| value.to_str().ok()),
            );
            if !after.is_zero() {
                return Err(ReportError::RetryAfter { after });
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
            return Err(ReportError::Rejected {
                status: status.as_u16(),
                message: refusal_reason(&read_answer(response).await),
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
