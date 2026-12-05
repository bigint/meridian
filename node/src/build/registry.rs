//! A small client for the builder's own registry (Docker's distribution, on
//! the builder's loopback): what pushing an image, listing the registry and
//! deleting tags need, over plain HTTP. The registry has no auth: only the
//! builder's host reaches it there, and nodes pull through their dockerd
//! over the tailnet, from Tailscale Serve at the builder's tailnet name,
//! with its ts.net certificate.
//!
//! Every name that goes into a path is checked first: a repository, a tag
//! or a digest with anything else in it is refused, never sent.

use std::path::Path;
use std::time::Duration;

use reqwest::{Method, Response, StatusCode, header};
use serde::Deserialize;
use tokio_util::io::ReaderStream;
use url::Url;

use crate::meridian::{BodyEnd, read_body};

/// How long a connection to the registry may take to open.
const CONNECT_TIMEOUT: Duration = Duration::from_secs(10);
/// A request's whole time, but a blob's upload.
const REQUEST_TIMEOUT: Duration = Duration::from_secs(60);
/// A blob upload's whole time: a layer may be gigabytes.
const UPLOAD_TIMEOUT: Duration = Duration::from_mins(30);
/// The most of a listing's or an error's body read.
const MAX_ANSWER_BYTES: usize = 4 << 20;
/// How much of an error body an error keeps.
const MAX_REASON_BYTES: usize = 300;
/// How many names one listing page asks for.
const PAGE: usize = 1000;

/// A call to the registry failed, or what it answered was wrong.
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

/// Where an image goes: its registry, repository and tag.
#[derive(Debug)]
pub(super) struct ImageRef {
    /// `host:port`.
    pub registry: String,
    pub repository: String,
    pub tag: String,
}

impl ImageRef {
    /// `host:port/repository:tag`, as Meridian names a build's image.
    pub(super) fn parse(image: &str) -> Result<Self, RegistryError> {
        let bad = || RegistryError::Reference(image.to_owned());
        let (registry, rest) = image.split_once('/').ok_or_else(bad)?;
        let (repository, tag) = rest.rsplit_once(':').ok_or_else(bad)?;
        check_repository(repository).map_err(|_| bad())?;
        check_tag(tag).map_err(|_| bad())?;
        Ok(Self {
            registry: registry.to_owned(),
            repository: repository.to_owned(),
            tag: tag.to_owned(),
        })
    }
}

/// A repository name as the distribution spec has it: lower-case path
/// components of letters and digits joined by `.`, `_` or `-`.
pub(super) fn check_repository(name: &str) -> Result<(), RegistryError> {
    let component = |part: &str| {
        let bytes = part.as_bytes();
        !bytes.is_empty()
            && bytes.first().is_some_and(u8::is_ascii_alphanumeric)
            && bytes.last().is_some_and(u8::is_ascii_alphanumeric)
            && bytes
                .iter()
                .all(|b| b.is_ascii_digit() || b.is_ascii_lowercase() || b"._-".contains(b))
    };
    if name.len() <= 255 && name.split('/').all(component) {
        Ok(())
    } else {
        Err(RegistryError::Repository(name.to_owned()))
    }
}

/// A tag: a letter, digit or `_`, then up to 127 of those, `.` and `-`.
pub(super) fn check_tag(tag: &str) -> Result<(), RegistryError> {
    let bytes = tag.as_bytes();
    let ok = (1..=128).contains(&bytes.len())
        && bytes.first().is_some_and(|b| *b != b'.' && *b != b'-')
        && bytes
            .iter()
            .all(|b| b.is_ascii_alphanumeric() || b"_.-".contains(b));
    if ok {
        Ok(())
    } else {
        Err(RegistryError::Tag(tag.to_owned()))
    }
}

/// `sha256:` and 64 lower-case hex digits: the hex alone, the name of the
/// blob's file in an OCI layout.
pub(super) fn sha256_hex(digest: &str) -> Result<&str, RegistryError> {
    digest
        .strip_prefix("sha256:")
        .filter(|hex| {
            hex.len() == 64
                && hex
                    .bytes()
                    .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
        })
        .ok_or_else(|| RegistryError::Digest(digest.to_owned()))
}

/// The registry at `http://<host:port>`. Cheap to clone.
#[derive(Debug)]
pub(super) struct Registry {
    client: reqwest::Client,
    /// `http://host:port/v2/`.
    base: Url,
}

impl Registry {
    /// The registry at `address`, `host:port`. Proxies in the environment
    /// are ignored: the registry is on this host's loopback.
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

    /// `path` under `/v2/`; every name in it already checked.
    fn url(&self, path: &str) -> Result<Url, RegistryError> {
        self.base
            .join(path)
            .map_err(|_| RegistryError::Address(format!("{}{path}", self.base)))
    }

    /// Sends `method` to `url` with the default timeout.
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

    /// Whether `repository` has blob `digest`.
    pub(super) async fn has_blob(
        &self,
        repository: &str,
        digest: &str,
    ) -> Result<bool, RegistryError> {
        sha256_hex(digest)?;
        let url = self.url(&format!("{repository}/blobs/{digest}"))?;
        let response = self.send(Method::HEAD, &url).await?;
        match response.status() {
            StatusCode::OK => Ok(true),
            StatusCode::NOT_FOUND => Ok(false),
            _ => Err(status_error(Method::HEAD, url, response).await),
        }
    }

    /// Uploads the file at `path`, `size` bytes, as blob `digest` of
    /// `repository` in one request, streamed from the disk. The registry
    /// checks the digest.
    pub(super) async fn upload_blob(
        &self,
        repository: &str,
        digest: &str,
        path: &Path,
        size: u64,
    ) -> Result<(), RegistryError> {
        sha256_hex(digest)?;
        let start = self.url(&format!("{repository}/blobs/uploads/"))?;
        let response = self.send(Method::POST, &start).await?;
        if response.status() != StatusCode::ACCEPTED {
            return Err(status_error(Method::POST, start, response).await);
        }
        let location = response
            .headers()
            .get(header::LOCATION)
            .and_then(|value| value.to_str().ok())
            .unwrap_or_default()
            .to_owned();
        let mut url = start.join(&location).map_err(|_| RegistryError::Location {
            url: start.to_string(),
            location: location.clone(),
        })?;
        if url.origin() != self.base.origin() {
            return Err(RegistryError::Location {
                url: start.to_string(),
                location,
            });
        }
        url.query_pairs_mut().append_pair("digest", digest);

        let file = tokio::fs::File::open(path)
            .await
            .map_err(|source| RegistryError::Open {
                path: path.display().to_string(),
                source,
            })?;
        let response = self
            .client
            .put(url.clone())
            .timeout(UPLOAD_TIMEOUT)
            .header(header::CONTENT_TYPE, "application/octet-stream")
            .header(header::CONTENT_LENGTH, size)
            .body(reqwest::Body::wrap_stream(ReaderStream::new(file)))
            .send()
            .await
            .map_err(|source| RegistryError::Send {
                method: Method::PUT,
                url: url.to_string(),
                source,
            })?;
        if response.status() != StatusCode::CREATED {
            return Err(status_error(Method::PUT, url, response).await);
        }
        check_stored(&url, &response, digest)
    }

    /// Puts `body`, a manifest of `media_type` whose digest is `digest`,
    /// under `reference` (a tag, or the digest itself) in `repository`.
    pub(super) async fn put_manifest(
        &self,
        repository: &str,
        reference: &str,
        media_type: &str,
        digest: &str,
        body: Vec<u8>,
    ) -> Result<(), RegistryError> {
        sha256_hex(digest)?;
        if reference != digest {
            check_tag(reference)?;
        }
        let url = self.url(&format!("{repository}/manifests/{reference}"))?;
        let response = self
            .client
            .put(url.clone())
            .timeout(REQUEST_TIMEOUT)
            .header(header::CONTENT_TYPE, media_type)
            .body(body)
            .send()
            .await
            .map_err(|source| RegistryError::Send {
                method: Method::PUT,
                url: url.to_string(),
                source,
            })?;
        if response.status() != StatusCode::CREATED {
            return Err(status_error(Method::PUT, url, response).await);
        }
        check_stored(&url, &response, digest)
    }

    /// Every repository the registry holds, at most `max`.
    pub(super) async fn repositories(&self, max: usize) -> Result<Vec<String>, RegistryError> {
        #[derive(Deserialize)]
        struct Catalog {
            #[serde(default)]
            repositories: Option<Vec<String>>,
        }
        let mut all: Vec<String> = Vec::new();
        loop {
            let mut url = self.url("_catalog")?;
            url.query_pairs_mut()
                .append_pair("n", &PAGE.to_string())
                .extend_pairs(all.last().map(|last| ("last", last.as_str())));
            let Some(page) = self.get_json::<Catalog>(url).await? else {
                return Ok(all);
            };
            let page = page.repositories.unwrap_or_default();
            let full = page.len() >= PAGE;
            let before = all.len();
            all.extend(page);
            all.truncate(max);
            // A page that adds nothing would ask for itself again.
            if !full || all.len() == max || all.len() == before {
                return Ok(all);
            }
        }
    }

    /// Every tag `repository` holds; none when the registry doesn't know it.
    pub(super) async fn tags(&self, repository: &str) -> Result<Vec<String>, RegistryError> {
        #[derive(Deserialize)]
        struct Tags {
            #[serde(default)]
            tags: Option<Vec<String>>,
        }
        check_repository(repository)?;
        let mut all: Vec<String> = Vec::new();
        loop {
            let mut url = self.url(&format!("{repository}/tags/list"))?;
            url.query_pairs_mut()
                .append_pair("n", &PAGE.to_string())
                .extend_pairs(all.last().map(|last| ("last", last.as_str())));
            let Some(page) = self.get_json::<Tags>(url).await? else {
                return Ok(all);
            };
            let page = page.tags.unwrap_or_default();
            let full = page.len() >= PAGE;
            let before = all.len();
            all.extend(page);
            if !full || all.len() == before {
                return Ok(all);
            }
        }
    }

    /// Deletes `tag` from `repository`: only the tag, so a manifest another
    /// tag holds stays. Whether it was there; a tag that isn't is gone too.
    pub(super) async fn delete_tag(
        &self,
        repository: &str,
        tag: &str,
    ) -> Result<bool, RegistryError> {
        check_repository(repository)?;
        check_tag(tag)?;
        let url = self.url(&format!("{repository}/manifests/{tag}"))?;
        let response = self.send(Method::DELETE, &url).await?;
        match response.status() {
            StatusCode::ACCEPTED | StatusCode::OK => Ok(true),
            StatusCode::NOT_FOUND => Ok(false),
            _ => Err(status_error(Method::DELETE, url, response).await),
        }
    }

    /// `url`'s JSON answer; `None` for a 404.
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

/// The registry's `Docker-Content-Digest` for what it stored at `url` must
/// be `want`.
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

/// The error for an answer with an unexpected status, with the start of
/// its body, which says why.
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
