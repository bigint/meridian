//! Sending a request to GitHub's API as the App or one of its installations:
//! the hold and the ETag cache around it, and its failures as messages
//! people can read.

use std::time::Duration;

use bytes::Bytes;
use meridian_proto::runtime::{report, version};
use reqwest::header::{ACCEPT, ETAG, HeaderMap, IF_NONE_MATCH, LINK, LOCATION};
use reqwest::redirect::{Attempt, Policy};
use reqwest::{Client, Method, Response, StatusCode};
use serde::Deserialize;
use serde::de::DeserializeOwned;
use time::OffsetDateTime;
use time::macros::format_description;
use url::Url;

use super::app::As;
use super::cache::{Answer, ENTRY_LIMIT};
use super::hold::{Limit, limit};
use super::{GitError, GitErrorKind, GitHub, same_origin, split_repo};

/// How long a connection to GitHub may take.
const CONNECT_TIMEOUT: Duration = Duration::from_secs(5);
/// How long a whole API request may take, its answer's body included.
const REQUEST_TIMEOUT: Duration = Duration::from_secs(20);
/// How long a tarball download waits for its answer's headers. The body has
/// no timeout: a large repository takes as long as it takes.
const DOWNLOAD_HEADER_TIMEOUT: Duration = Duration::from_secs(30);
/// The most redirects followed.
const MAX_REDIRECTS: usize = 10;

#[derive(Debug, thiserror::Error)]
enum RedirectError {
    #[error("stopped after {MAX_REDIRECTS} redirects")]
    TooMany,
    /// The credentials go with every request the API client sends, so a
    /// redirect elsewhere would carry them there.
    #[error("refused a redirect to another host")]
    OtherHost,
}

/// The HTTP clients the GitHub client sends with.
#[derive(Clone, Debug)]
pub(super) struct Clients {
    /// API calls: redirects only to where they came from.
    api: Client,
    /// The tarball call, whose redirect is a pre-signed download URL fetched
    /// without credentials.
    api_no_redirect: Client,
    /// Downloads, with no credentials and no overall timeout.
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

/// An answer, its body read.
struct Reply {
    status: StatusCode,
    headers: HeaderMap,
    /// The `Link` header, kept apart since a cached answer has only it.
    link: Option<String>,
    body: Bytes,
}

/// The `message` of a JSON error answer.
fn message(body: &[u8]) -> String {
    #[derive(Deserialize)]
    struct Body {
        #[serde(default)]
        message: String,
    }
    serde_json::from_slice::<Body>(body).map_or_default(|b| b.message)
}

/// The URL of the `rel="next"` page in a `Link` header.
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

fn rate_limited(until: OffsetDateTime) -> GitError {
    let at = until
        .format(format_description!("[hour]:[minute]"))
        .unwrap_or_default();
    GitError {
        message: format!(
            "GitHub's API rate limit is used up until {at} UTC. Meridian asks again after that."
        ),
        kind: GitErrorKind::RateLimited,
    }
}

/// The most of one answer Meridian reads: a page of repositories or
/// branches is far smaller, and anything bigger isn't an answer it wants.
const MAX_BODY: usize = 16 << 20;

/// The answer's body, failing once it passes [`MAX_BODY`].
async fn read_capped(url: &Url, mut response: reqwest::Response) -> Result<Vec<u8>, GitError> {
    let mut body = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(|e| unanswered(url, e))? {
        if body.len() + chunk.len() > MAX_BODY {
            return Err(GitError::other(format!(
                "GET {url}: the answer is larger than {} MiB",
                MAX_BODY >> 20
            )));
        }
        body.extend_from_slice(&chunk);
    }
    Ok(body)
}

/// `GET <url>: <what went wrong>` for a request that got no answer.
fn unanswered(url: &Url, err: reqwest::Error) -> GitError {
    GitError::other(format!("GET {url}: {}", report(&err.without_url())))
}

/// `GET <url>: <status> - <GitHub's message>` for an answer that isn't a
/// success. A 404 is [`GitErrorKind::NotFound`].
fn refused(url: &Url, reply: &Reply) -> GitError {
    let mut text = format!("GET {url}: {}", reply.status.as_u16());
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

impl GitHub {
    fn clients(&self) -> Result<&Clients, GitError> {
        self.inner
            .clients
            .as_ref()
            .ok_or_else(|| GitError::other("GitHub's HTTP client couldn't be made"))
    }

    /// Nothing is sent while a hold is in force.
    fn check_hold(&self) -> Result<(), GitError> {
        match self
            .inner
            .hold
            .lock()
            .ok()
            .and_then(|mut h| h.check(OffsetDateTime::now_utc()))
        {
            Some(until) => Err(rate_limited(until)),
            None => Ok(()),
        }
    }

    /// A request to `url` with GitHub's headers, carrying `bearer`.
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

    /// GETs `url` as `who`. While a hold is in force nothing is sent; an
    /// answer that says to stop starts one. A kept answer's ETag goes as
    /// `If-None-Match`, and a 304 is answered with what was kept.
    async fn send(&self, client: &Client, url: &Url, who: As<'_>) -> Result<Reply, GitError> {
        self.check_hold()?;
        let key = format!("etag:{}:{url}", who.cache_key());
        let cached = self.inner.cache.lock().ok().and_then(|mut c| c.get(&key));
        let bearer = self.bearer(who).await?;
        let mut request = Self::request(client, Method::GET, url, bearer);
        if let Some(answer) = &cached {
            request = request.header(IF_NONE_MATCH, &answer.etag);
        }
        let response = request.send().await.map_err(|e| unanswered(url, e))?;
        let status = response.status();
        let headers = response.headers().clone();
        let body = bytes::Bytes::from(read_capped(url, response).await?);
        match limit(status, &headers, &message(&body)) {
            Limit::Fine => {}
            Limit::Exhausted => {
                self.start_hold(&headers);
            }
            Limit::Refused => return Err(rate_limited(self.start_hold(&headers))),
        }
        let link = headers
            .get(LINK)
            .and_then(|v| v.to_str().ok())
            .map(str::to_owned);
        if status == StatusCode::NOT_MODIFIED
            && let Some(answer) = cached
        {
            return Ok(Reply {
                status: StatusCode::OK,
                headers,
                link: answer.link,
                body: answer.body,
            });
        }
        if status == StatusCode::OK
            && body.len() <= ENTRY_LIMIT
            && let Some(etag) = headers.get(ETAG).and_then(|v| v.to_str().ok())
            && let Ok(mut cache) = self.inner.cache.lock()
        {
            cache.put(
                key,
                Answer {
                    etag: etag.to_owned(),
                    link: link.clone(),
                    body: body.clone(),
                },
            );
        }
        Ok(Reply {
            status,
            headers,
            link,
            body,
        })
    }

    fn start_hold(&self, headers: &HeaderMap) -> OffsetDateTime {
        let now = OffsetDateTime::now_utc();
        self.inner
            .hold
            .lock()
            .map_or(now, |mut h| h.start(headers, now))
    }

    /// Sends `method` to `url` as `who` with `body` as JSON, past the ETag
    /// cache: for changes. While a hold is in force nothing is sent. Gives
    /// the answer's JSON, or `None` for an answer with no body, such as a
    /// 204.
    pub(super) async fn change_json<T: DeserializeOwned>(
        &self,
        method: Method,
        url: Url,
        who: As<'_>,
        body: Option<&serde_json::Value>,
    ) -> Result<Option<T>, GitError> {
        let bearer = self.bearer(who).await?;
        self.change_json_with(method, url, bearer, body).await
    }

    /// [`Self::change_json`] carrying `bearer`, for the call that gets an
    /// installation's token, which can't ask for one.
    pub(super) async fn change_json_with<T: DeserializeOwned>(
        &self,
        method: Method,
        url: Url,
        bearer: Option<String>,
        body: Option<&serde_json::Value>,
    ) -> Result<Option<T>, GitError> {
        self.check_hold()?;
        let mut request = Self::request(&self.clients()?.api, method.clone(), &url, bearer);
        if let Some(body) = body {
            request = request.json(body);
        }
        let response = request.send().await.map_err(|e| unanswered(&url, e))?;
        let status = response.status();
        let headers = response.headers().clone();
        let body = Bytes::from(read_capped(&url, response).await?);
        match limit(status, &headers, &message(&body)) {
            Limit::Fine => {}
            Limit::Exhausted => {
                self.start_hold(&headers);
            }
            Limit::Refused => return Err(rate_limited(self.start_hold(&headers))),
        }
        if !status.is_success() {
            let reply = Reply {
                status,
                headers,
                link: None,
                body,
            };
            let mut err = refused(&url, &reply);
            err.message = err.message.replacen("GET", method.as_str(), 1);
            return Err(unreadable(err, status));
        }
        if body.is_empty() {
            return Ok(None);
        }
        serde_json::from_slice(&body)
            .map(Some)
            .map_err(|err| GitError::other(format!("{method} {url}: {err}")))
    }

    /// GETs `url` as `who` and reads its JSON, with the answer's `Link`
    /// header.
    pub(super) async fn get_json<T: DeserializeOwned>(
        &self,
        url: Url,
        who: As<'_>,
    ) -> Result<(T, Option<String>), GitError> {
        let reply = self.send(&self.clients()?.api, &url, who).await?;
        if !reply.status.is_success() {
            return Err(refused(&url, &reply));
        }
        let value = serde_json::from_slice(&reply.body)
            .map_err(|err| GitError::other(format!("GET {url}: {err}")))?;
        Ok((value, reply.link))
    }

    /// Streams the gzip tar of `repo` at `sha`. GitHub answers the API call
    /// with a redirect to a pre-signed download URL, which is fetched without
    /// credentials. Only the wait for the download's headers is bounded: the
    /// caller bounds the body. No error quotes the download URL's query,
    /// which is a short-lived credential.
    pub async fn tarball(&self, repo: &str, sha: &str) -> Result<Response, GitError> {
        let (owner, name) = split_repo(repo)?;
        let url = Self::endpoint(&["repos", owner, name, "tarball", sha]);
        let clients = self.clients()?;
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
            _ => return Err(unreadable(refused(&url, &reply), reply.status)),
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

/// A 403 is [`GitErrorKind::NotFound`] too: GitHub answers 403 for a
/// repository the App wasn't granted, and 404 for one it can't see. A 403
/// for the rate limit never gets here: it became a hold.
fn unreadable(mut err: GitError, status: StatusCode) -> GitError {
    if err.kind == GitErrorKind::Other
        && matches!(status, StatusCode::FORBIDDEN | StatusCode::NOT_FOUND)
    {
        err.kind = GitErrorKind::NotFound;
    }
    err
}
