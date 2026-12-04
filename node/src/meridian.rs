//! The HTTP client `meridian-node`, its agent and `meridian-builder` share
//! for Meridian's `/agent` endpoints: Meridian's URL, the agent token as a
//! bearer token, and TLS that trusts the system roots or only the key
//! `MERIDIAN_PIN` names. Each user keeps its own endpoints and their errors.

use std::fmt;
use std::net::IpAddr;
use std::time::Duration;

use meridian_proto::pin::{self, InvalidPin, Pin, TlsError};
use reqwest::redirect::Policy;
use reqwest::{Method, RequestBuilder};
use url::{Host, Url};

pub const URL_ENV: &str = "MERIDIAN_URL";
const TOKEN_ENV: &str = "MERIDIAN_TOKEN";

/// How long a connection may take to open.
const CONNECT_TIMEOUT: Duration = Duration::from_secs(30);
const KEEPALIVE: Duration = Duration::from_secs(30);
/// How long an idle connection is kept for the next request: well under
/// the 10 s Meridian keeps one, so no request goes out on a connection
/// Meridian is closing.
const IDLE_TIMEOUT: Duration = Duration::from_secs(5);
/// The most of an answer's body [`read_answer`] reads.
pub const MAX_ANSWER: usize = 64 << 10;
/// The most of a refusal's reason [`refusal_reason`] keeps.
const MAX_REASON: usize = 200;

/// Where Meridian is and how to reach it, from the environment.
#[derive(Clone)]
pub struct Config {
    /// `MERIDIAN_URL`: Meridian's base URL; may carry a path prefix.
    pub url: Url,
    /// `MERIDIAN_TOKEN`: this server's agent token.
    pub token: String,
    /// `MERIDIAN_PIN`: the only certificate key to trust; none trusts the
    /// system roots.
    pub pin: Option<Pin>,
}

impl fmt::Debug for Config {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Config")
            .field("url", &self.url.as_str())
            .field("token", &"<redacted>")
            .field("pin", &self.pin)
            .finish()
    }
}

/// A missing or malformed Meridian setting: a usage error.
#[derive(Debug, thiserror::Error)]
pub enum ConfigError {
    #[error("MERIDIAN_URL is required")]
    UrlRequired,
    #[error("MERIDIAN_URL {url:?} is not a URL")]
    BadUrl {
        url: String,
        #[source]
        source: url::ParseError,
    },
    #[error("MERIDIAN_URL {0:?} must be http:// or https://")]
    BadScheme(String),
    #[error("MERIDIAN_TOKEN is required")]
    TokenRequired,
    #[error(transparent)]
    Pin(#[from] InvalidPin),
}

impl Config {
    /// Reads `MERIDIAN_URL`, `MERIDIAN_TOKEN` and `MERIDIAN_PIN`.
    pub fn from_env() -> Result<Self, ConfigError> {
        let raw = env(URL_ENV);
        if raw.is_empty() {
            return Err(ConfigError::UrlRequired);
        }
        let url = Url::parse(&raw).map_err(|source| ConfigError::BadUrl {
            url: raw.clone(),
            source,
        })?;
        if !matches!(url.scheme(), "http" | "https") {
            return Err(ConfigError::BadScheme(raw));
        }
        let token = env(TOKEN_ENV);
        if token.is_empty() {
            return Err(ConfigError::TokenRequired);
        }
        let pin = Pin::from_setting(&env(pin::PIN_ENV))?;
        Ok(Self { url, token, pin })
    }

    /// Whether the token would cross the network in the clear: an `http`
    /// URL to anything but loopback.
    pub fn is_plain_http(&self) -> bool {
        if self.url.scheme() != "http" {
            return false;
        }
        match self.url.host() {
            Some(Host::Domain(name)) => name != "localhost" && !name.ends_with(".localhost"),
            Some(Host::Ipv4(ip)) => !IpAddr::V4(ip).is_loopback(),
            Some(Host::Ipv6(ip)) => !IpAddr::V6(ip).is_loopback(),
            None => true,
        }
    }
}

/// An environment variable, empty when unset or not UTF-8.
fn env(name: &str) -> String {
    std::env::var(name).unwrap_or_default()
}

/// A request to Meridian failed.
#[derive(Debug, thiserror::Error)]
pub enum MeridianError {
    #[error(transparent)]
    Tls(#[from] TlsError),
    #[error("setting up the HTTP client")]
    Client(#[source] reqwest::Error),
    #[error("{0} is not a URL")]
    Url(String, #[source] url::ParseError),
    /// The request didn't get an answer: no connection, a timeout, or a
    /// body that broke off.
    #[error("{method} {path}")]
    Send {
        method: Method,
        path: String,
        #[source]
        source: reqwest::Error,
    },
    /// Meridian answered with a status the caller doesn't handle.
    #[error("{method} {path}: status {status}")]
    Status {
        method: Method,
        path: String,
        status: u16,
    },
}

/// The client for Meridian's `/agent` endpoints. Cheap to clone.
#[derive(Clone)]
pub struct Meridian {
    client: reqwest::Client,
    /// The base URL without its trailing slashes: a path is appended as is.
    base: String,
    token: String,
}

impl fmt::Debug for Meridian {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Meridian")
            .field("base", &self.base)
            .finish_non_exhaustive()
    }
}

impl Meridian {
    /// A client that says it is `user_agent` (`meridian-node/<version>`) and
    /// gives each request `timeout` overall; none for requests that set
    /// their own, such as a source download. Redirects are never followed:
    /// that would send the token to wherever the redirect points, and turn
    /// a POST into a GET. A redirect is the unexpected status it is.
    pub fn new(
        config: &Config,
        user_agent: &str,
        timeout: Option<Duration>,
    ) -> Result<Self, MeridianError> {
        let tls = pin::client_config(config.pin)?;
        let mut builder = reqwest::Client::builder()
            .use_preconfigured_tls(tls)
            .user_agent(user_agent)
            .connect_timeout(CONNECT_TIMEOUT)
            .tcp_keepalive(KEEPALIVE)
            .pool_idle_timeout(IDLE_TIMEOUT)
            .redirect(Policy::none());
        if let Some(timeout) = timeout {
            builder = builder.timeout(timeout);
        }
        let client = builder.build().map_err(MeridianError::Client)?;
        Ok(Self {
            client,
            base: config.url.as_str().trim_end_matches('/').to_owned(),
            token: config.token.clone(),
        })
    }

    /// Meridian's base URL, without a trailing slash.
    pub fn base(&self) -> &str {
        &self.base
    }

    /// `path` (`/agent/desired`) under Meridian's base URL, keeping any
    /// prefix the base has.
    pub fn url(&self, path: &str) -> Result<Url, MeridianError> {
        let joined = format!("{}{path}", self.base);
        Url::parse(&joined).map_err(|source| MeridianError::Url(joined, source))
    }

    /// A request for `path` carrying the agent token.
    pub fn request(&self, method: Method, path: &str) -> Result<RequestBuilder, MeridianError> {
        Ok(self.request_to(method, self.url(path)?))
    }

    /// A request for `url`, made once with [`Meridian::url`], carrying the
    /// agent token.
    pub fn request_to(&self, method: Method, url: Url) -> RequestBuilder {
        self.client.request(method, url).bearer_auth(&self.token)
    }

    /// The underlying client, for a request [`Meridian::request`] doesn't
    /// fit.
    pub fn client(&self) -> &reqwest::Client {
        &self.client
    }
}

/// How reading a body ended.
#[derive(Debug)]
pub enum BodyEnd {
    /// All of it arrived.
    Complete,
    /// It was longer than the limit: the rest is left unread.
    Cut,
    /// It broke off.
    Broke(reqwest::Error),
}

/// Up to `limit` bytes of `response`'s body, and how reading it ended.
pub async fn read_body(mut response: reqwest::Response, limit: usize) -> (Vec<u8>, BodyEnd) {
    let mut body = Vec::new();
    loop {
        match response.chunk().await {
            Ok(Some(chunk)) => {
                let room = limit - body.len();
                if chunk.len() > room {
                    body.extend_from_slice(&chunk[..room]);
                    return (body, BodyEnd::Cut);
                }
                body.extend_from_slice(&chunk);
            }
            Ok(None) => return (body, BodyEnd::Complete),
            Err(err) => return (body, BodyEnd::Broke(err)),
        }
    }
}

/// Up to [`MAX_ANSWER`] bytes of `response`'s body: whatever arrived, for a
/// short answer or a refusal's reason.
pub async fn read_answer(response: reqwest::Response) -> Vec<u8> {
    read_body(response, MAX_ANSWER).await.0
}

/// Why Meridian refused a request, from its answer's `body`, for an error
/// or a log line: the `errors` of a `{"errors": [...]}` body, else the text
/// itself, at most [`MAX_REASON`] bytes.
pub fn refusal_reason(body: &[u8]) -> String {
    #[derive(serde::Deserialize)]
    struct Errors {
        errors: Vec<String>,
    }
    let reason = match serde_json::from_slice::<Errors>(body) {
        Ok(Errors { errors }) => errors.join("; "),
        Err(_) => String::from_utf8_lossy(body).into_owned(),
    };
    cut(reason.trim(), MAX_REASON).trim().to_owned()
}

/// `text` cut to at most `limit` bytes, between characters.
pub fn cut(text: &str, limit: usize) -> &str {
    &text[..text.floor_char_boundary(limit)]
}
