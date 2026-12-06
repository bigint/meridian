//! The node's endpoints on Meridian: the desired state it polls, the
//! reports it sends back, and a moving volume's data.

use meridian_proto::node::{
    DESIRED_PATH, Desired, MAX_DESIRED_BYTES, REPORTS_PATH, Report, VOLUMES_PATH, etag,
};
use reqwest::header::IF_NONE_MATCH;
use reqwest::{Body, Method, Response, StatusCode};
use uuid::Uuid;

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
}

/// [`Meridian`] with the node's endpoints.
#[derive(Debug)]
pub struct NodeApi {
    meridian: Meridian,
    /// For a volume's data, which takes as long as it takes.
    transfer: Meridian,
}

impl NodeApi {
    /// `meridian` bounds each request's time; `transfer` doesn't.
    pub fn new(meridian: Meridian, transfer: Meridian) -> Self {
        Self { meridian, transfer }
    }

    /// Sends the archive of the volume `deployment` moves to another node.
    pub async fn send_volume(&self, deployment: Uuid, archive: Body) -> Result<(), MeridianError> {
        let path = format!("{VOLUMES_PATH}/{deployment}");
        let request = self
            .transfer
            .request(Method::PUT, &path)?
            .header(reqwest::header::CONTENT_TYPE, "application/x-tar")
            .body(archive);
        let response = send(request, Method::PUT, &path).await?;
        success(response, Method::PUT, &path).map(drop)
    }

    /// Tells Meridian the volume `deployment` moves couldn't be sent, and
    /// why: the move fails.
    pub async fn volume_failed(&self, deployment: Uuid, error: &str) -> Result<(), MeridianError> {
        let path = format!("{VOLUMES_PATH}/{deployment}/failed");
        let request = self
            .meridian
            .request(Method::POST, &path)?
            .json(&serde_json::json!({ "error": error }));
        let response = send(request, Method::POST, &path).await?;
        success(response, Method::POST, &path).map(drop)
    }

    /// The archive of the volume `deployment` moves here, as it arrives.
    pub async fn fetch_volume(&self, deployment: Uuid) -> Result<Response, MeridianError> {
        let path = format!("{VOLUMES_PATH}/{deployment}");
        let request = self.transfer.request(Method::GET, &path)?;
        let response = send(request, Method::GET, &path).await?;
        success(response, Method::GET, &path)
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
        if response.status() == StatusCode::BAD_REQUEST {
            // The refusal's reason, when it can be read: the status alone
            // still says enough.
            return Err(ReportError::Rejected {
                status: StatusCode::BAD_REQUEST.as_u16(),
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
