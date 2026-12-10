use std::time::Duration;
use uuid::Uuid;

use bytes::Bytes;
use meridian_proto::build::{
    self, BuildJob, BuildResult, CLAIM_PATH, ClaimRequest, PRUNE_PATH, PRUNED_PATH, PruneList,
    PruneRequest, Pruned,
};
use meridian_proto::runtime::report;
use reqwest::{Method, Response, StatusCode, header};
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;

use crate::backoff::{doubled, jittered, unit};
use crate::meridian::{BodyEnd, Meridian, MeridianError, read_body};

const REQUEST_TIMEOUT: Duration = Duration::from_secs(30);
/// GitHub may take minutes for a big repository.
const SOURCE_TIMEOUT: Duration = Duration::from_mins(10);
const MAX_ANSWER_BYTES: usize = 1 << 20;
/// A minute short of the build's quiet limit, so a restarting control plane still gets the result.
pub(super) const FINISH_FOR: Duration =
    build::BUILDER_QUIET_AFTER.saturating_sub(Duration::from_mins(1));
const FINISH_BACKOFF: Duration = Duration::from_secs(1);
const FINISH_BACKOFF_CEILING: Duration = Duration::from_secs(30);

#[derive(Debug, thiserror::Error)]
pub enum ApiError {
    #[error(transparent)]
    Meridian(#[from] MeridianError),
    #[error("{method} {path}: reading the answer")]
    Read {
        method: Method,
        path: String,
        #[source]
        source: reqwest::Error,
    },
    #[error("POST {CLAIM_PATH}: decoding the job")]
    Decode(#[source] serde_json::Error),
    #[error("POST {CLAIM_PATH}: a job without an id or image")]
    Incomplete,
    #[error("encoding a claim")]
    EncodeClaim(#[source] serde_json::Error),
    #[error("encoding the build's result")]
    Encode(#[source] serde_json::Error),
    #[error("POST {PRUNE_PATH}: decoding the answer")]
    DecodePrune(#[source] serde_json::Error),
    #[error("encoding a prune request")]
    EncodePrune(#[source] serde_json::Error),
}

#[derive(Debug)]
pub(super) enum Appended {
    Yes,
    /// 409: cancelled or replaced; 404: no longer this builder's.
    Cancelled,
}

#[derive(Debug, PartialEq, Eq)]
pub(super) enum Finished {
    /// Also a repeat of a recorded result whose first answer was lost.
    Recorded,
    /// 409: the build stopped first; 404: no longer this builder's.
    Stopped,
}

#[derive(Debug, Clone)]
pub(super) struct Api {
    meridian: Meridian,
}

impl Api {
    pub(super) fn new(meridian: Meridian) -> Self {
        Self { meridian }
    }

    /// `running` names the builds it is still running: any other it holds is let go.
    pub(super) async fn claim(&self, running: &[Uuid]) -> Result<Option<BuildJob>, ApiError> {
        let request = ClaimRequest {
            running: running.to_vec(),
        };
        let body = Bytes::from(serde_json::to_vec(&request).map_err(ApiError::EncodeClaim)?);
        let (status, body) = self
            .call(
                Method::POST,
                CLAIM_PATH,
                Some(body),
                Some("application/json"),
            )
            .await?;
        match status {
            StatusCode::NO_CONTENT => Ok(None),
            StatusCode::OK => {
                let job: BuildJob = serde_json::from_slice(&body).map_err(ApiError::Decode)?;
                if job.id.is_nil() || job.image.is_empty() {
                    return Err(ApiError::Incomplete);
                }
                Ok(Some(job))
            }
            status => Err(status_error(Method::POST, CLAIM_PATH, status)),
        }
    }

    pub(super) async fn source(&self, id: Uuid) -> Result<Response, ApiError> {
        let path = build::source_path(id);
        let response = self
            .meridian
            .request(Method::GET, &path)?
            .timeout(SOURCE_TIMEOUT)
            .send()
            .await
            .map_err(|source| send_error(Method::GET, &path, source))?;
        if response.status() != StatusCode::OK {
            return Err(status_error(Method::GET, &path, response.status()));
        }
        Ok(response)
    }

    /// An empty post is the builder's heartbeat.
    pub(super) async fn append_log(&self, id: Uuid, text: Bytes) -> Result<Appended, ApiError> {
        let path = build::log_path(id);
        let (status, _) = self
            .call(
                Method::POST,
                &path,
                Some(text),
                Some(build::LOG_CONTENT_TYPE),
            )
            .await?;
        match status {
            StatusCode::CONFLICT | StatusCode::NOT_FOUND => Ok(Appended::Cancelled),
            status if status.is_success() => Ok(Appended::Yes),
            status => Err(status_error(Method::POST, &path, status)),
        }
    }

    pub(super) async fn finish(
        &self,
        id: Uuid,
        result: &BuildResult,
        within: Duration,
        stop: &CancellationToken,
    ) -> Result<Finished, ApiError> {
        let body = Bytes::from(serde_json::to_vec(result).map_err(ApiError::Encode)?);
        let path = build::finish_path(id);
        let give_up = Instant::now() + within;
        let mut failures = 0;
        loop {
            let err = match self
                .call(
                    Method::POST,
                    &path,
                    Some(body.clone()),
                    Some("application/json"),
                )
                .await
            {
                Ok((StatusCode::CONFLICT | StatusCode::NOT_FOUND, _)) => {
                    return Ok(Finished::Stopped);
                }
                Ok((status, _)) if status.is_success() => return Ok(Finished::Recorded),
                Ok((status, _)) if status.is_client_error() => {
                    return Err(status_error(Method::POST, &path, status));
                }
                Ok((status, _)) => status_error(Method::POST, &path, status),
                Err(err) => err,
            };
            if failures == 0 {
                tracing::warn!("build {id}: {}; trying again", report(&err));
            }
            // A heartbeat, so the build isn't failed as quiet; its 409 can't tell a done build from a cancelled one.
            let _ = self.append_log(id, Bytes::new()).await;
            let wait = jittered(
                doubled(FINISH_BACKOFF, FINISH_BACKOFF_CEILING, failures),
                unit(),
            );
            failures += 1;
            if Instant::now() + wait > give_up {
                return Err(err);
            }
            tokio::select! {
                () = tokio::time::sleep(wait) => {}
                () = stop.cancelled() => return Err(err),
            }
        }
    }

    pub(super) async fn prune(&self, request: &PruneRequest) -> Result<PruneList, ApiError> {
        let body = Bytes::from(serde_json::to_vec(request).map_err(ApiError::EncodePrune)?);
        let (status, answer) = self
            .call(
                Method::POST,
                PRUNE_PATH,
                Some(body),
                Some("application/json"),
            )
            .await?;
        if status != StatusCode::OK {
            return Err(status_error(Method::POST, PRUNE_PATH, status));
        }
        serde_json::from_slice(&answer).map_err(ApiError::DecodePrune)
    }

    pub(super) async fn pruned(&self, pruned: &Pruned) -> Result<(), ApiError> {
        let body = Bytes::from(serde_json::to_vec(pruned).map_err(ApiError::EncodePrune)?);
        let (status, _) = self
            .call(
                Method::POST,
                PRUNED_PATH,
                Some(body),
                Some("application/json"),
            )
            .await?;
        if !status.is_success() {
            return Err(status_error(Method::POST, PRUNED_PATH, status));
        }
        Ok(())
    }

    async fn call(
        &self,
        method: Method,
        path: &str,
        body: Option<Bytes>,
        content_type: Option<&str>,
    ) -> Result<(StatusCode, Vec<u8>), ApiError> {
        let mut request = self
            .meridian
            .request(method.clone(), path)?
            .timeout(REQUEST_TIMEOUT);
        if let Some(content_type) = content_type {
            request = request.header(header::CONTENT_TYPE, content_type);
        }
        if let Some(body) = body {
            request = request.body(body);
        }
        let response = request
            .send()
            .await
            .map_err(|source| send_error(method.clone(), path, source))?;
        let status = response.status();
        match read_body(response, MAX_ANSWER_BYTES).await {
            (answer, BodyEnd::Complete | BodyEnd::Cut) => Ok((status, answer)),
            (_, BodyEnd::Broke(source)) => Err(ApiError::Read {
                method,
                path: path.to_owned(),
                source,
            }),
        }
    }
}

fn send_error(method: Method, path: &str, source: reqwest::Error) -> ApiError {
    ApiError::Meridian(MeridianError::Send {
        method,
        path: path.to_owned(),
        source,
    })
}

fn status_error(method: Method, path: &str, status: StatusCode) -> ApiError {
    ApiError::Meridian(MeridianError::Status {
        method,
        path: path.to_owned(),
        status: status.as_u16(),
    })
}
