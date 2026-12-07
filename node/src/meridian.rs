use std::fmt;
use std::net::IpAddr;
use std::time::Duration;

use meridian_proto::tls::{self, TlsError};
use reqwest::redirect::Policy;
use reqwest::{Method, RequestBuilder};
use url::{Host, Url};

pub const URL_ENV: &str = "MERIDIAN_URL";
const TOKEN_ENV: &str = "MERIDIAN_TOKEN";

const CONNECT_TIMEOUT: Duration = Duration::from_secs(30);
const KEEPALIVE: Duration = Duration::from_secs(30);
/// Under the 10 s Meridian keeps an idle connection, so no request goes out on one it is closing.
const IDLE_TIMEOUT: Duration = Duration::from_secs(5);
pub const MAX_ANSWER: usize = 64 << 10;
const MAX_REASON: usize = 200;

#[derive(Clone)]
pub struct Config {
    pub url: Url,
    pub token: String,
}

impl fmt::Debug for Config {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Config")
            .field("url", &self.url.as_str())
            .field("token", &"<redacted>")
            .finish()
    }
}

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
}

impl Config {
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
        Ok(Self { url, token })
    }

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

fn env(name: &str) -> String {
    std::env::var(name).unwrap_or_default()
}

#[derive(Debug, thiserror::Error)]
pub enum MeridianError {
    #[error(transparent)]
    Tls(#[from] TlsError),
    #[error("setting up the HTTP client")]
    Client(#[source] reqwest::Error),
    #[error("{0} is not a URL")]
    Url(String, #[source] url::ParseError),
    #[error("{method} {path}")]
    Send {
        method: Method,
        path: String,
        #[source]
        source: reqwest::Error,
    },
    #[error("{method} {path}: status {status}")]
    Status {
        method: Method,
        path: String,
        status: u16,
    },
}

#[derive(Clone)]
pub struct Meridian {
    client: reqwest::Client,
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
    /// Never follows redirects: that would send the token elsewhere and turn a POST into a GET.
    pub fn new(
        config: &Config,
        user_agent: &str,
        timeout: Option<Duration>,
    ) -> Result<Self, MeridianError> {
        let tls = tls::client_config()?;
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

    pub fn url(&self, path: &str) -> Result<Url, MeridianError> {
        let joined = format!("{}{path}", self.base);
        Url::parse(&joined).map_err(|source| MeridianError::Url(joined, source))
    }

    pub fn request(&self, method: Method, path: &str) -> Result<RequestBuilder, MeridianError> {
        Ok(self.request_to(method, self.url(path)?))
    }

    pub fn request_to(&self, method: Method, url: Url) -> RequestBuilder {
        self.client.request(method, url).bearer_auth(&self.token)
    }
}

#[derive(Debug)]
pub enum BodyEnd {
    Complete,
    Cut,
    Broke(reqwest::Error),
}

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

pub async fn read_answer(response: reqwest::Response) -> Vec<u8> {
    read_body(response, MAX_ANSWER).await.0
}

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

pub fn cut(text: &str, limit: usize) -> &str {
    &text[..text.floor_char_boundary(limit)]
}
