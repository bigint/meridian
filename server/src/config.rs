//! The server's settings, read from the environment once at start. The
//! variable names, defaults and error messages are the ones the installer,
//! `bin/dev` and the image already set and document.

use std::env;
use std::path::Path;
use std::sync::OnceLock;

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use tracing::level_filters::LevelFilter;
use url::Url;

/// Where the web app's dev server listens when `MERIDIAN_WEB_ADDR` is unset.
pub const DEFAULT_WEB_ADDR: &str = "127.0.0.1:3001";
/// The GitHub repository Meridian was released from, `owner/name`:
/// `MERIDIAN_REPOSITORY`, which a release's image sets to its own, else
/// `bigint/meridian`. So a fork's join lines fetch the fork's `install.sh`,
/// and install the fork's images.
pub fn repository() -> &'static str {
    static REPOSITORY: OnceLock<String> = OnceLock::new();
    REPOSITORY.get_or_init(|| {
        trimmed(|name| env::var(name).ok(), "MERIDIAN_REPOSITORY")
            .unwrap_or_else(|| "bigint/meridian".to_owned())
    })
}
/// The shortest `MERIDIAN_SECRET_KEY` taken, in bytes: it roots sessions,
/// the setup code and live grants.
pub const MIN_SECRET_KEY: usize = 32;

/// What is wrong with the environment. The messages are the ones operators
/// see in the log when Meridian refuses to start.
#[derive(Debug, thiserror::Error)]
pub enum ConfigError {
    #[error(
        "MERIDIAN_URL must be the address Meridian is reached at, such as https://meridian.example.com (got {0:?})"
    )]
    Url(String),
    #[error("MERIDIAN_SECRET_KEY is required")]
    NoSecretKey,
    // The value is a secret, so the message doesn't echo it.
    #[error(
        "MERIDIAN_SECRET_KEY must be at least {MIN_SECRET_KEY} bytes, got {0} (make one with openssl rand -hex 64)"
    )]
    ShortSecretKey(usize),
    #[error(
        "MERIDIAN_DATABASE_URL is required: the Postgres Meridian keeps its records in, such as postgres://meridian:…@localhost/meridian"
    )]
    NoDatabaseUrl,
    #[error(
        "MERIDIAN_CLICKHOUSE_URL is required: the ClickHouse Meridian keeps its history in, such as http://localhost:8123"
    )]
    NoClickHouseUrl,
    #[error("PORT must be a port number (got {0:?})")]
    Port(String),
    #[error("MERIDIAN_WEB_DIR must be the built web app, a folder holding index.html (got {0:?})")]
    WebDir(String),
    #[error("MERIDIAN_LOG_LEVEL must be trace, debug, info, warn or error (got {0:?})")]
    LogLevel(String),
    // The value is a secret, so neither message echoes it.
    #[error(
        "MERIDIAN_SECRETS_KEY must be standard base64 of 32 random bytes (make one with openssl rand -base64 32)"
    )]
    SecretsKeyEncoding,
    #[error(
        "MERIDIAN_SECRETS_KEY must decode to 32 bytes, got {0} (make one with openssl rand -base64 32)"
    )]
    SecretsKeyLength(usize),
}

/// The process configuration. Only `MERIDIAN_URL`, `MERIDIAN_SECRET_KEY`,
/// `MERIDIAN_DATABASE_URL` and `MERIDIAN_CLICKHOUSE_URL` are required.
#[derive(Clone)]
pub struct Config {
    /// `MERIDIAN_URL`: where people reach Meridian. Meridian speaks plain
    /// HTTP; an `https://` URL means something in front (Tailscale Serve, a
    /// Cloudflare Tunnel, another proxy) does HTTPS.
    pub url: Url,
    /// Whether `url` is HTTPS: cookies are Secure and responses carry HSTS.
    pub https: bool,
    /// `MERIDIAN_SECRET_KEY`: the root of the setup code and the live-grant
    /// key.
    pub secret_key: String,
    /// `MERIDIAN_DATABASE_URL`: the Postgres Meridian keeps its records in.
    pub database_url: String,
    /// `PORT`, default 3000.
    pub port: u16,
    /// `MERIDIAN_LOG_LEVEL`: trace, debug, info (the default), warn or
    /// error. `RUST_LOG` overrides it.
    pub log_level: LevelFilter,
    /// `MERIDIAN_VERSION`, which the image sets, else `dev`.
    pub version: String,
    /// `MERIDIAN_WEB_DIR`: the built web app Meridian serves, a folder
    /// holding `index.html`. Empty proxies to `MERIDIAN_WEB_ADDR` instead, as
    /// in development.
    pub web_dir: String,
    /// `MERIDIAN_WEB_ADDR`, default `127.0.0.1:3001`: the web app's dev
    /// server, used only while `MERIDIAN_WEB_DIR` is empty.
    pub web_addr: String,
    /// `MERIDIAN_IMAGES`, default [`default_images`]: the registry and owner
    /// `install.sh` pulled Meridian's images from, such as `ghcr.io/acme`
    /// for a fork, which join lines and the agent line carry.
    pub images: String,
    /// `GITHUB_PAT`: the GitHub token used when none is kept in settings.
    pub github_token: String,
    /// `GITHUB_API_URL`, default `https://api.github.com/`.
    pub github_api_url: String,
    /// `MERIDIAN_CLICKHOUSE_*`: the ClickHouse the installer (or `bin/dev`)
    /// runs beside Meridian, which keeps history in it.
    pub clickhouse: ClickHouseConfig,
    /// `MERIDIAN_SECRETS_KEY`, 32 bytes; `None` when unset, and then nothing
    /// can be sealed.
    pub secrets_key: Option<[u8; 32]>,
}

/// The `MERIDIAN_CLICKHOUSE_*` variables.
#[derive(Clone)]
pub struct ClickHouseConfig {
    /// `MERIDIAN_CLICKHOUSE_URL`, required.
    pub url: String,
    /// `MERIDIAN_CLICKHOUSE_USER`; empty is ClickHouse's `default`.
    pub user: String,
    /// `MERIDIAN_CLICKHOUSE_PASSWORD`.
    pub password: String,
    /// `MERIDIAN_CLICKHOUSE_DB`, default `meridian`.
    pub database: String,
}

impl Config {
    /// Reads the process environment.
    pub fn from_env() -> Result<Self, ConfigError> {
        Self::from_lookup(|name| env::var(name).ok())
    }

    /// Reads the variables through `lookup`, which returns `None` for an
    /// unset variable. Every value is trimmed, and a blank one is unset.
    pub fn from_lookup(lookup: impl Fn(&str) -> Option<String>) -> Result<Self, ConfigError> {
        let get = |name: &str| trimmed(&lookup, name).unwrap_or_default();
        let or = |name: &str, default: &str| {
            trimmed(&lookup, name).unwrap_or_else(|| default.to_owned())
        };

        let raw_url = get("MERIDIAN_URL");
        let url = Url::parse(&raw_url)
            .ok()
            .filter(|u| u.host_str().is_some_and(|h| !h.is_empty()))
            .filter(|u| matches!(u.scheme(), "http" | "https"))
            .ok_or_else(|| ConfigError::Url(raw_url.clone()))?;
        let https = url.scheme() == "https";

        let secret_key = secret_key(&lookup)?;

        let raw_port = or("PORT", "3000");
        let port = raw_port
            .parse::<u16>()
            .map_err(|_| ConfigError::Port(raw_port.clone()))?;

        let log_level = parse_level(&get("MERIDIAN_LOG_LEVEL"))?;

        let database_url = database_url(&lookup)?;

        let clickhouse = ClickHouseConfig {
            url: get("MERIDIAN_CLICKHOUSE_URL"),
            user: get("MERIDIAN_CLICKHOUSE_USER"),
            password: get("MERIDIAN_CLICKHOUSE_PASSWORD"),
            database: or("MERIDIAN_CLICKHOUSE_DB", "meridian"),
        };
        if clickhouse.url.is_empty() {
            return Err(ConfigError::NoClickHouseUrl);
        }

        let web_dir = get("MERIDIAN_WEB_DIR");
        if !web_dir.is_empty() && !Path::new(&web_dir).join("index.html").is_file() {
            return Err(ConfigError::WebDir(web_dir));
        }

        let vault_key = trimmed(&lookup, "MERIDIAN_SECRETS_KEY")
            .map(|raw| decode_secrets_key(&raw))
            .transpose()?;

        Ok(Self {
            url,
            https,
            secret_key,
            database_url,
            port,
            log_level,
            version: version(&lookup),
            web_dir,
            web_addr: or("MERIDIAN_WEB_ADDR", DEFAULT_WEB_ADDR),
            images: or("MERIDIAN_IMAGES", &default_images())
                .trim_end_matches('/')
                .to_owned(),
            github_token: get("GITHUB_PAT"),
            github_api_url: or("GITHUB_API_URL", "https://api.github.com/"),
            clickhouse,
            secrets_key: vault_key,
        })
    }
}

/// Where Meridian's images come from when `MERIDIAN_IMAGES` is unset, as
/// the release's `install.sh` has it: GHCR, under [`repository`]'s owner in
/// lowercase, as GHCR names it.
pub fn default_images() -> String {
    let repository = repository();
    let owner = repository
        .split_once('/')
        .map_or(repository, |(owner, _)| owner);
    format!("ghcr.io/{}", owner.to_ascii_lowercase())
}

/// The variable `name` through `lookup`, trimmed; `None` when it is unset or
/// blank. A trailing newline from an env file or a secret file is no part of
/// a value.
fn trimmed(lookup: impl Fn(&str) -> Option<String>, name: &str) -> Option<String> {
    lookup(name)
        .map(|value| value.trim().to_owned())
        .filter(|value| !value.is_empty())
}

/// `MERIDIAN_SECRET_KEY`, at least [`MIN_SECRET_KEY`] bytes.
fn secret_key(lookup: impl Fn(&str) -> Option<String>) -> Result<String, ConfigError> {
    let key = trimmed(lookup, "MERIDIAN_SECRET_KEY").ok_or(ConfigError::NoSecretKey)?;
    if key.len() < MIN_SECRET_KEY {
        return Err(ConfigError::ShortSecretKey(key.len()));
    }
    Ok(key)
}

/// `MERIDIAN_DATABASE_URL`, required.
fn database_url(lookup: impl Fn(&str) -> Option<String>) -> Result<String, ConfigError> {
    trimmed(lookup, "MERIDIAN_DATABASE_URL").ok_or(ConfigError::NoDatabaseUrl)
}

/// The release this is: `MERIDIAN_VERSION`, which the image sets, else
/// `dev`.
fn version(lookup: impl Fn(&str) -> Option<String>) -> String {
    trimmed(lookup, "MERIDIAN_VERSION").unwrap_or_else(|| "dev".to_owned())
}

/// The secret key a command run beside the server uses, such as `meridian
/// setup-code`: only it matters there.
pub fn secret_key_from_env() -> Result<String, ConfigError> {
    secret_key(|name| env::var(name).ok())
}

/// The database a command run beside the server uses: only
/// `MERIDIAN_DATABASE_URL` matters there, so it works without the rest.
pub fn database_url_from_env() -> Result<String, ConfigError> {
    database_url(|name| env::var(name).ok())
}

/// The release, for `meridian --version`.
pub fn version_from_env() -> String {
    version(|name| env::var(name).ok())
}

fn parse_level(raw: &str) -> Result<LevelFilter, ConfigError> {
    match raw.trim().to_lowercase().as_str() {
        "" | "info" => Ok(LevelFilter::INFO),
        "trace" => Ok(LevelFilter::TRACE),
        "debug" => Ok(LevelFilter::DEBUG),
        "warn" => Ok(LevelFilter::WARN),
        "error" => Ok(LevelFilter::ERROR),
        _ => Err(ConfigError::LogLevel(raw.to_owned())),
    }
}

fn decode_secrets_key(raw: &str) -> Result<[u8; 32], ConfigError> {
    let bytes = STANDARD
        .decode(raw)
        .map_err(|_| ConfigError::SecretsKeyEncoding)?;
    let len = bytes.len();
    bytes
        .try_into()
        .map_err(|_| ConfigError::SecretsKeyLength(len))
}
