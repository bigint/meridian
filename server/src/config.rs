//! Names, defaults and messages here match what the installer, `bin/dev` and the image document.

use std::env;
use std::path::PathBuf;
use std::sync::OnceLock;

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use url::Url;

// A fork's image sets `MERIDIAN_REPOSITORY`, so its join lines fetch the fork's `install.sh` and images.
pub fn repository() -> &'static str {
    static REPOSITORY: OnceLock<String> = OnceLock::new();
    REPOSITORY.get_or_init(|| {
        trimmed("MERIDIAN_REPOSITORY").unwrap_or_else(|| "bigint/meridian".to_owned())
    })
}
pub const MIN_SECRET_KEY: usize = 32;

#[derive(Debug, thiserror::Error)]
pub enum ConfigError {
    #[error(
        "MERIDIAN_URL must be the address Meridian is reached at, such as https://meridian.example.com (got {0:?})"
    )]
    Url(String),
    #[error(
        "MERIDIAN_PEER_URL must be where other Meridian replicas reach this one, such as http://meridian-2:80 (got {0:?})"
    )]
    PeerUrl(String),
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
    #[error(
        "MERIDIAN_SECRETS_KEY is required: it seals the secrets Meridian keeps (make one with openssl rand -base64 32)"
    )]
    NoSecretsKey,
    #[error("PORT must be a port number (got {0:?})")]
    Port(String),
    #[error("MERIDIAN_WEB_DIR must be the built web app, a folder holding index.html (got {0:?})")]
    WebDir(String),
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

#[derive(Clone)]
pub struct Config {
    // Meridian speaks plain HTTP; an `https://` URL means a proxy in front does HTTPS.
    pub url: Url,
    pub https: bool,
    pub secret_key: String,
    pub database_url: String,
    pub port: u16,
    pub version: String,
    pub web_dir: Option<PathBuf>,
    pub clickhouse: ClickHouseConfig,
    pub secrets_key: [u8; 32],
    /// Where other replicas reach this one: `MERIDIAN_PEER_URL`, or this host's name and port.
    pub peer_url: Url,
}

#[derive(Clone)]
pub struct ClickHouseConfig {
    pub url: String,
    // Empty is ClickHouse's `default`.
    pub user: String,
    pub password: String,
    pub database: String,
}

impl Config {
    pub fn from_env() -> Result<Self, ConfigError> {
        let get = |name: &str| trimmed(name).unwrap_or_default();
        let or = |name: &str, default: &str| trimmed(name).unwrap_or_else(|| default.to_owned());

        let raw_url = get("MERIDIAN_URL");
        let url = Url::parse(&raw_url)
            .ok()
            .filter(|u| u.host_str().is_some_and(|h| !h.is_empty()))
            .filter(|u| matches!(u.scheme(), "http" | "https"))
            .ok_or_else(|| ConfigError::Url(raw_url.clone()))?;
        let https = url.scheme() == "https";

        let secret_key = secret_key_from_env()?;

        let raw_port = or("PORT", "3000");
        let port = raw_port
            .parse::<u16>()
            .map_err(|_| ConfigError::Port(raw_port.clone()))?;

        let database_url = database_url_from_env()?;

        let clickhouse = ClickHouseConfig {
            url: get("MERIDIAN_CLICKHOUSE_URL"),
            user: get("MERIDIAN_CLICKHOUSE_USER"),
            password: get("MERIDIAN_CLICKHOUSE_PASSWORD"),
            database: or("MERIDIAN_CLICKHOUSE_DB", "meridian"),
        };
        if clickhouse.url.is_empty() {
            return Err(ConfigError::NoClickHouseUrl);
        }

        let web_dir = trimmed("MERIDIAN_WEB_DIR").map(PathBuf::from);
        if let Some(dir) = &web_dir
            && !dir.join("index.html").is_file()
        {
            return Err(ConfigError::WebDir(dir.display().to_string()));
        }

        let raw_peer = trimmed("MERIDIAN_PEER_URL").unwrap_or_else(|| {
            let host = trimmed("HOSTNAME").unwrap_or_else(|| "localhost".to_owned());
            format!("http://{host}:{port}")
        });
        let peer_url = Url::parse(&raw_peer)
            .ok()
            .filter(|u| matches!(u.scheme(), "http" | "https") && u.host_str().is_some())
            .ok_or(ConfigError::PeerUrl(raw_peer))?;

        let vault_key = trimmed("MERIDIAN_SECRETS_KEY")
            .ok_or(ConfigError::NoSecretsKey)
            .and_then(|raw| decode_secrets_key(&raw))?;

        Ok(Self {
            url,
            https,
            secret_key,
            database_url,
            port,
            version: version_from_env(),
            web_dir,
            clickhouse,
            secrets_key: vault_key,
            peer_url,
        })
    }
}

fn trimmed(name: &str) -> Option<String> {
    env::var(name)
        .ok()
        .map(|value| value.trim().to_owned())
        .filter(|value| !value.is_empty())
}

pub fn secret_key_from_env() -> Result<String, ConfigError> {
    let key = trimmed("MERIDIAN_SECRET_KEY").ok_or(ConfigError::NoSecretKey)?;
    if key.len() < MIN_SECRET_KEY {
        return Err(ConfigError::ShortSecretKey(key.len()));
    }
    Ok(key)
}

pub fn database_url_from_env() -> Result<String, ConfigError> {
    trimmed("MERIDIAN_DATABASE_URL").ok_or(ConfigError::NoDatabaseUrl)
}

pub fn version_from_env() -> String {
    trimmed("MERIDIAN_VERSION").unwrap_or_else(|| "dev".to_owned())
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
