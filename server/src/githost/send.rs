use std::time::Duration;

use bytes::Bytes;
use meridian_proto::runtime::{report, version};
use reqwest::header::{ACCEPT, HeaderMap, LINK, LOCATION};
use reqwest::redirect::{Attempt, Policy};
use reqwest::{Client, Method, Response, StatusCode};
use serde::Deserialize;
use serde::de::DeserializeOwned;
use url::Url;

use super::app::As;
use super::{GitError, GitErrorKind, GitHub, same_origin, split_repo};

const CONNECT_TIMEOUT: Duration = Duration::from_secs(5);
const REQUEST_TIMEOUT: Duration = Duration::from_secs(20);
/// The body has no timeout: a large repository takes as long as it takes.
const DOWNLOAD_HEADER_TIMEOUT: Duration = Duration::from_secs(30);
const MAX_REDIRECTS: usize = 10;

#[derive(Debug, thiserror::Error)]
enum RedirectError {
    #[error("stopped after {MAX_REDIRECTS} redirects")]
    TooMany,
    /// Credentials go with every API request, so a redirect elsewhere would carry them.
    #[error("refused a redirect to another host")]
    OtherHost,
}

#[derive(Clone, Debug)]
pub(super) struct Clients {
    /// Redirects only to the same origin.
    api: Client,
    /// Its redirect is a pre-signed download URL, fetched without credentials.
    api_no_redirect: Client,
    /// No credentials and no overall timeout.
    download: Client,
}

impl Clients {
    pub(super) fn new() -> Result<Self, reqwest::Error> {
        // GitHub requires a User-Agent.
        let user_agent = format!("meridian-server/{}", version());
        let api = || {
            Client::builder()
                .connect_timeout(CONNECT_TIMEOUT)
                .timeout(REQUEST_TIMEOUT)
                .user_agent(&user_agent)
        };
        Ok(Self {
            api: api().redirect(Policy::custom(same_origin_only)).build()?,
            api_no_redirect: api().redirect(Policy::none()).build()?,
            download: Client::builder()
                .connect_timeout(CONNECT_TIMEOUT)
                .user_agent(&user_agent)
                .build()?,
        })
    }
}

fn same_origin_only(attempt: Attempt<'_>) -> reqwest::redirect::Action {
    let Some(first) = attempt.previous().first() else {
        return attempt.follow();
    };
    if attempt.previous().len() >= MAX_REDIRECTS {
        attempt.error(RedirectError::TooMany)
    } else if same_origin(attempt.url(), first) {
        attempt.follow()
    } else {
        attempt.error(RedirectError::OtherHost)
    }
}

struct Reply {
    status: StatusCode,
    headers: HeaderMap,
    body: Bytes,
}

fn message(body: &[u8]) -> String {
    #[derive(Deserialize)]
    struct Body {
        #[serde(default)]
        message: String,
    }
    serde_json::from_slice::<Body>(body).map_or_default(|b| b.message)
}

pub(super) fn next_page(link: &str) -> Option<Url> {
    link.split(',').find_map(|part| {
        let (target, params) = part.split_once(';')?;
        params
            .split(';')
            .any(|p| p.trim() == r#"rel="next""#)
            .then(|| target.trim().trim_start_matches('<').trim_end_matches('>'))
            .and_then(|u| Url::parse(u).ok())
    })
}

fn unanswered(method: &Method, url: &Url, err: reqwest::Error) -> GitError {
    GitError::other(format!("{method} {url}: {}", report(&err.without_url())))
}

fn refused(method: &Method, url: &Url, reply: &Reply) -> GitError {
    let mut text = format!("{method} {url}: {}", reply.status.as_u16());
    let said = message(&reply.body);
    if !said.is_empty() {
        text = format!("{text} - {said}");
    }
    GitError {
        message: text,
        kind: if reply.status == StatusCode::NOT_FOUND {
            GitErrorKind::NotFound
        } else {
            GitErrorKind::Other
        },
    }
}

/// Sends the request and reads the whole answer.
async fn answer(
    method: &Method,
    url: &Url,
    request: reqwest::RequestBuilder,
) -> Result<Reply, GitError> {
    let response = request
        .send()
        .await
        .map_err(|e| unanswered(method, url, e))?;
    let status = response.status();
    let headers = response.headers().clone();
    let body = response
        .bytes()
        .await
        .map_err(|e| unanswered(method, url, e))?;
    Ok(Reply {
        status,
        headers,
        body,
    })
}

impl GitHub {
    fn request(
        client: &Client,
        method: Method,
        url: &Url,
        bearer: Option<String>,
    ) -> reqwest::RequestBuilder {
        let mut request = client
            .request(method, url.clone())
            .header(ACCEPT, "application/vnd.github+json")
            .header("X-GitHub-Api-Version", "2022-11-28");
        if let Some(bearer) = bearer {
            request = request.bearer_auth(bearer);
        }
        request
    }

    async fn send(&self, client: &Client, url: &Url, who: As<'_>) -> Result<Reply, GitError> {
        let bearer = self.bearer(who).await?;
        let request = Self::request(client, Method::GET, url, bearer);
        answer(&Method::GET, url, request).await
    }

    /// Sends as the App, with its JWT. `None` for an answer with no body, such as a 204.
    pub(super) async fn change_json<T: DeserializeOwned>(
        &self,
        method: Method,
        url: Url,
        jwt: String,
        body: Option<&serde_json::Value>,
    ) -> Result<Option<T>, GitError> {
        let mut request = Self::request(&self.inner.clients.api, method.clone(), &url, Some(jwt));
        if let Some(body) = body {
            request = request.json(body);
        }
        let reply = answer(&method, &url, request).await?;
        if !reply.status.is_success() {
            return Err(unreadable(refused(&method, &url, &reply), reply.status));
        }
        if reply.body.is_empty() {
            return Ok(None);
        }
        serde_json::from_slice(&reply.body)
            .map(Some)
            .map_err(|err| GitError::other(format!("{method} {url}: {err}")))
    }

    pub(super) async fn get_json<T: DeserializeOwned>(
        &self,
        url: Url,
        who: As<'_>,
    ) -> Result<(T, Option<String>), GitError> {
        let reply = self.send(&self.inner.clients.api, &url, who).await?;
        if !reply.status.is_success() {
            return Err(refused(&Method::GET, &url, &reply));
        }
        let value = serde_json::from_slice(&reply.body)
            .map_err(|err| GitError::other(format!("GET {url}: {err}")))?;
        let link = reply
            .headers
            .get(LINK)
            .and_then(|v| v.to_str().ok())
            .map(str::to_owned);
        Ok((value, link))
    }

    /// No error quotes the download URL's query: it is a short-lived credential.
    pub async fn tarball(&self, repo: &str, sha: &str) -> Result<Response, GitError> {
        let (owner, name) = split_repo(repo)?;
        let url = Self::endpoint(&["repos", owner, name, "tarball", sha]);
        let clients = &self.inner.clients;
        let reply = self
            .send(&clients.api_no_redirect, &url, As::Owner(owner))
            .await?;
        match reply.status {
            StatusCode::FOUND => {}
            StatusCode::OK => {
                return Err(GitError::other(format!(
                    "GET {url}: GitHub answered without a redirect to the tarball"
                )));
            }
            _ => {
                return Err(unreadable(
                    refused(&Method::GET, &url, &reply),
                    reply.status,
                ));
            }
        }
        let location = reply
            .headers
            .get(LOCATION)
            .and_then(|v| v.to_str().ok())
            .and_then(|l| url.join(l).ok())
            .ok_or_else(|| {
                GitError::other(format!(
                    "GET {url}: GitHub's redirect has no usable Location"
                ))
            })?;
        let mut shown = location.clone();
        shown.set_query(None);
        shown.set_fragment(None);
        let download = clients.download.get(location).send();
        let got = match tokio::time::timeout(DOWNLOAD_HEADER_TIMEOUT, download).await {
            Ok(Ok(got)) => got,
            Ok(Err(err)) => {
                return Err(GitError::other(format!(
                    "GET {shown}: {}",
                    report(&err.without_url())
                )));
            }
            Err(_) => {
                return Err(GitError::other(format!(
                    "GET {shown}: no answer within {} seconds",
                    DOWNLOAD_HEADER_TIMEOUT.as_secs()
                )));
            }
        };
        let status = got.status();
        if status != StatusCode::OK {
            let err = GitError::other(format!("GET {shown}: {}", status.as_u16()));
            return Err(unreadable(err, status));
        }
        Ok(got)
    }
}

/// GitHub answers 403 for a repository the App wasn't granted.
fn unreadable(mut err: GitError, status: StatusCode) -> GitError {
    if err.kind == GitErrorKind::Other
        && matches!(status, StatusCode::FORBIDDEN | StatusCode::NOT_FOUND)
    {
        err.kind = GitErrorKind::NotFound;
    }
    err
}
