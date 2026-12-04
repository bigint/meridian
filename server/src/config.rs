//! The server's settings, read from the environment once at start. The
//! variable names, defaults and error messages are the ones the installer,
//! `bin/dev` and the image already set and document.

use std::env;

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use tracing::level_filters::LevelFilter;
use url::Url;

/// Where the Next.js server listens when `MERIDIAN_WEB_ADDR` is unset.
pub const DEFAULT_WEB_ADDR: &str = "127.0.0.1:3001";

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
    #[error("unknown log level {0:?}")]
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
    /// `MERIDIAN_URL`: where people reach Meridian.
    pub url: Url,
    /// Whether `url` is HTTPS: cookies are Secure and HTTP is redirected.
    pub https: bool,
    /// `MERIDIAN_SECRET_KEY`: the root of the setup code and the live-grant
    /// key.
    pub secret_key: String,
    /// `MERIDIAN_DATABASE_URL`: the Postgres Meridian keeps its records in.
    pub database_url: String,
    /// `PORT`, default 3000.
    pub port: u16,
    /// `MERIDIAN_LOG_LEVEL`: debug, info (the default), warn or error.
    pub log_level: LevelFilter,
    /// `MERIDIAN_VERSION`, default `dev`.
    pub version: String,
    /// `MERIDIAN_WEB_DIR`: the Next.js build to start; empty starts none.
    pub web_dir: String,
    /// `MERIDIAN_WEB_USER`: the user Next.js runs as; empty runs it as this
    /// process's user.
    pub web_user: String,
    /// `MERIDIAN_WEB_ADDR`, default `127.0.0.1:3001`: where Next.js listens.
    pub web_addr: String,
    /// `MERIDIAN_PIN`: `sha256//<base64 SPKI>` of this server's certificate,
    /// which join lines carry; empty means the system roots.
    pub pin: String,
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

/// The `MERIDIAN_CLICKHOUSE_*` variables, each trimmed.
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
    /// unset variable.
    pub fn from_lookup(lookup: impl Fn(&str) -> Option<String>) -> Result<Self, ConfigError> {
        let get = |name: &str| lookup(name).unwrap_or_default();
        let or = |name: &str, default: &str| {
            let value = get(name);
            if value.is_empty() {
                default.to_owned()
            } else {
                value
            }
        };

        let raw_url = get("MERIDIAN_URL").trim().to_owned();
        let url = Url::parse(&raw_url)
            .ok()
            .filter(|u| u.host_str().is_some_and(|h| !h.is_empty()))
            .filter(|u| matches!(u.scheme(), "http" | "https"))
            .ok_or_else(|| ConfigError::Url(raw_url.clone()))?;
        let https = url.scheme() == "https";

        let secret_key = get("MERIDIAN_SECRET_KEY");
        if secret_key.is_empty() {
            return Err(ConfigError::NoSecretKey);
        }

        let raw_port = or("PORT", "3000");
        let port = raw_port
            .parse::<u16>()
            .map_err(|_| ConfigError::Port(raw_port.clone()))?;

        let log_level = parse_level(&get("MERIDIAN_LOG_LEVEL"))?;

        let database_url = get("MERIDIAN_DATABASE_URL").trim().to_owned();
        if database_url.is_empty() {
            return Err(ConfigError::NoDatabaseUrl);
        }

        let trimmed = |name: &str| get(name).trim().to_owned();
        let clickhouse = ClickHouseConfig {
            url: trimmed("MERIDIAN_CLICKHOUSE_URL"),
            user: trimmed("MERIDIAN_CLICKHOUSE_USER"),
            password: trimmed("MERIDIAN_CLICKHOUSE_PASSWORD"),
            database: Some(trimmed("MERIDIAN_CLICKHOUSE_DB"))
                .filter(|db| !db.is_empty())
                .unwrap_or_else(|| "meridian".to_owned()),
        };
        if clickhouse.url.is_empty() {
            return Err(ConfigError::NoClickHouseUrl);
        }

        let vault_key = match get("MERIDIAN_SECRETS_KEY").trim() {
            "" => None,
            raw => Some(decode_secrets_key(raw)?),
        };

        Ok(Self {
            url,
            https,
            secret_key,
            database_url,
            port,
            log_level,
            version: or("MERIDIAN_VERSION", "dev"),
            web_dir: get("MERIDIAN_WEB_DIR"),
            web_user: get("MERIDIAN_WEB_USER"),
            web_addr: or("MERIDIAN_WEB_ADDR", DEFAULT_WEB_ADDR),
            pin: get("MERIDIAN_PIN").trim().to_owned(),
            github_token: get("GITHUB_PAT"),
            github_api_url: or("GITHUB_API_URL", "https://api.github.com/"),
            clickhouse,
            secrets_key: vault_key,
        })
    }
}

/// The database a command run beside the server uses: only
/// `MERIDIAN_DATABASE_URL` matters there, so it works without the rest.
pub fn database_url_from_env() -> Result<String, ConfigError> {
    match env::var("MERIDIAN_DATABASE_URL") {
        Ok(url) if !url.trim().is_empty() => Ok(url.trim().to_owned()),
        _ => Err(ConfigError::NoDatabaseUrl),
    }
}

fn parse_level(raw: &str) -> Result<LevelFilter, ConfigError> {
    match raw.trim().to_lowercase().as_str() {
        "" | "info" => Ok(LevelFilter::INFO),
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
