//! The registry has no auth: only the builder's host reaches it, on loopback.

mod list;
mod names;
mod upload;

use std::time::Duration;

use reqwest::{Method, Response, StatusCode};
use url::Url;

use crate::meridian::{BodyEnd, read_body};
pub(super) use names::{ImageRef, sha256_hex};

const CONNECT_TIMEOUT: Duration = Duration::from_secs(10);
const REQUEST_TIMEOUT: Duration = Duration::from_secs(60);
const MAX_ANSWER_BYTES: usize = 4 << 20;
const MAX_REASON_BYTES: usize = 300;

#[derive(Debug, thiserror::Error)]
pub enum RegistryError {
    #[error("making the registry client")]
    Client(#[source] reqwest::Error),
    #[error("{0:?} isn't a registry address")]
    Address(String),
    #[error("{0:?} isn't an image reference this builder pushes")]
    Reference(String),
    #[error("{0:?} isn't a repository name")]
    Repository(String),
    #[error("{0:?} isn't a tag")]
    Tag(String),
    #[error("{0:?} isn't a sha256 digest")]
    Digest(String),
    #[error("{method} {url}")]
    Send {
        method: Method,
        url: String,
        #[source]
        source: reqwest::Error,
    },
    #[error("{method} {url}: {status}: {reason}")]
    Status {
        method: Method,
        url: String,
        status: StatusCode,
        reason: String,
    },
    #[error("{method} {url}: reading the answer")]
    Read {
        method: Method,
        url: String,
        #[source]
        source: reqwest::Error,
    },
    #[error("{url}: the answer isn't what the registry API sends")]
    Decode {
        url: String,
        #[source]
        source: serde_json::Error,
    },
    #[error("{url}: the upload's location {location:?} isn't on the registry")]
    Location { url: String, location: String },
    #[error("{url}: the registry stored {got:?}, not {want}")]
    Stored {
        url: String,
        want: String,
        got: String,
    },
    #[error("opening {path}")]
    Open {
        path: String,
        #[source]
        source: std::io::Error,
    },
}

#[derive(Debug)]
pub(super) struct Registry {
    client: reqwest::Client,
    base: Url,
}

impl Registry {
    /// Ignores proxies in the environment: the registry is on loopback.
    pub(super) fn new(address: &str, user_agent: &str) -> Result<Self, RegistryError> {
        let bad = || RegistryError::Address(address.to_owned());
        if address.is_empty() || address.contains(['/', '@', '?', '#']) {
            return Err(bad());
        }
        let base = Url::parse(&format!("http://{address}/v2/")).map_err(|_| bad())?;
        if base.host().is_none() || base.path() != "/v2/" {
            return Err(bad());
        }
        let client = reqwest::Client::builder()
            .user_agent(user_agent)
            .connect_timeout(CONNECT_TIMEOUT)
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .build()
            .map_err(RegistryError::Client)?;
        Ok(Self { client, base })
    }

    /// Every name in `path` must be checked first.
    fn url(&self, path: &str) -> Result<Url, RegistryError> {
        self.base
            .join(path)
            .map_err(|_| RegistryError::Address(format!("{}{path}", self.base)))
    }

    async fn send(&self, method: Method, url: &Url) -> Result<Response, RegistryError> {
        self.client
            .request(method.clone(), url.clone())
            .timeout(REQUEST_TIMEOUT)
            .send()
            .await
            .map_err(|source| RegistryError::Send {
                method,
                url: url.to_string(),
                source,
            })
    }

    async fn get_json<T: serde::de::DeserializeOwned>(
        &self,
        url: Url,
    ) -> Result<Option<T>, RegistryError> {
        let response = self.send(Method::GET, &url).await?;
        match response.status() {
            StatusCode::OK => {}
            StatusCode::NOT_FOUND => return Ok(None),
            _ => return Err(status_error(Method::GET, url, response).await),
        }
        let body = match read_body(response, MAX_ANSWER_BYTES).await {
            (body, BodyEnd::Complete | BodyEnd::Cut) => body,
            (_, BodyEnd::Broke(source)) => {
                return Err(RegistryError::Read {
                    method: Method::GET,
                    url: url.to_string(),
                    source,
                });
            }
        };
        serde_json::from_slice(&body)
            .map(Some)
            .map_err(|source| RegistryError::Decode {
                url: url.to_string(),
                source,
            })
    }
}

fn check_stored(url: &Url, response: &Response, want: &str) -> Result<(), RegistryError> {
    let got = response
        .headers()
        .get("docker-content-digest")
        .and_then(|value| value.to_str().ok())
        .unwrap_or_default();
    if got == want {
        Ok(())
    } else {
        Err(RegistryError::Stored {
            url: url.to_string(),
            want: want.to_owned(),
            got: got.to_owned(),
        })
    }
}

async fn status_error(method: Method, url: Url, response: Response) -> RegistryError {
    let status = response.status();
    let (body, _) = read_body(response, MAX_REASON_BYTES).await;
    RegistryError::Status {
        method,
        url: url.to_string(),
        status,
        reason: String::from_utf8_lossy(&body).trim().to_owned(),
    }
}
