//! The agent's settings (meridian-node's observer), read once from the environment.

use std::collections::BTreeMap;
use std::fmt;
use std::fs;
use std::net::IpAddr;
use std::path::PathBuf;
use std::time::Duration;

use meridian_proto::duration::{format_duration, parse_go_duration};
use meridian_proto::pin::{self, InvalidPin, Pin};
use url::{Host, Url};

const DEFAULT_INTERVAL: Duration = Duration::from_secs(15);
const DEFAULT_STATE_DIR: &str = "/var/lib/meridian-node";
const DEFAULT_DOCKER_HOST: &str = "unix:///var/run/docker.sock";

/// Host files come first: inside meridian-node's container, `/etc/machine-id`
/// and the hostname are the container's own.
const MACHINE_ID_PATHS: [&str; 2] = ["/host/etc/machine-id", "/etc/machine-id"];
const HOSTNAME_PATHS: [&str; 1] = ["/host/etc/hostname"];
/// The kernel's hostname, the last resort: the container's.
const KERNEL_HOSTNAME: &str = "/proc/sys/kernel/hostname";

pub struct Config {
    /// `MERIDIAN_URL` without a trailing slash; may carry a path prefix.
    /// Empty only with `--print`, which posts nothing.
    pub url: String,
    /// `MERIDIAN_TOKEN`: this server's agent token.
    pub token: String,
    /// `MERIDIAN_PIN`: the only certificate key to trust.
    pub pin: Option<Pin>,
    /// `DOCKER_HOST`: `unix://` or `tcp://`.
    pub docker_host: String,
    /// `MERIDIAN_INTERVAL`: how often a snapshot goes, before jitter.
    pub interval: Duration,
    /// `MERIDIAN_LABELS`, such as `region=sgp,provider=ovh`.
    pub labels: BTreeMap<String, String>,
    pub machine_id: String,
    pub hostname: String,
    /// `MERIDIAN_LIVE`: hold the live line for stats while a page watches.
    pub live: bool,
    /// `MERIDIAN_LOGS`: tail container logs over the live line, and collect
    /// metrics, logs and requests for Meridian's history while it asks.
    pub logs: bool,
    /// `MERIDIAN_STATE_DIR`: where the shipped log positions are kept.
    pub state_dir: PathBuf,
}

impl fmt::Debug for Config {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Config")
            .field("url", &self.url)
            .field("token", &"<redacted>")
            .field("pin", &self.pin)
            .field("docker_host", &self.docker_host)
            .field("interval", &self.interval)
            .field("labels", &self.labels)
            .field("machine_id", &self.machine_id)
            .field("hostname", &self.hostname)
            .field("live", &self.live)
            .field("logs", &self.logs)
            .field("state_dir", &self.state_dir)
            .finish()
    }
}

/// A missing or malformed setting: a usage error.
#[derive(Debug, thiserror::Error)]
pub enum ConfigError {
    #[error("MERIDIAN_URL must be an http(s) URL, got {0:?}")]
    BadUrl(String),
    #[error("MERIDIAN_URL is required")]
    UrlRequired,
    #[error("MERIDIAN_TOKEN is required")]
    TokenRequired,
    #[error(transparent)]
    Pin(#[from] InvalidPin),
    #[error("MERIDIAN_INTERVAL: {0:?} is not a duration")]
    Interval(String),
    #[error("MERIDIAN_INTERVAL must be at least 1s, got {0}")]
    IntervalTooShort(String),
    #[error("{name}: {value:?} is not a boolean (use 1/true or 0/false)")]
    Switch { name: &'static str, value: String },
    #[error("MERIDIAN_LABELS: {0:?} is not key=value")]
    Label(String),
    #[error(
        "no machine id: set MERIDIAN_MACHINE_ID or mount the host's /etc/machine-id at /host/etc/machine-id"
    )]
    NoMachineId,
}

impl Config {
    /// Reads the environment. `require_server` asks for Meridian's URL and
    /// token, which `--print` does without.
    pub fn from_env(require_server: bool) -> Result<Self, ConfigError> {
        let url = match env("MERIDIAN_URL").trim() {
            "" => String::new(),
            raw => {
                let valid = Url::parse(raw).is_ok_and(|url| {
                    matches!(url.scheme(), "http" | "https") && url.host().is_some()
                });
                if !valid {
                    return Err(ConfigError::BadUrl(raw.to_owned()));
                }
                raw.trim_end_matches('/').to_owned()
            }
        };
        let pin = Pin::from_setting(&env(pin::PIN_ENV))?;
        let token = env("MERIDIAN_TOKEN").trim().to_owned();
        if require_server {
            if url.is_empty() {
                return Err(ConfigError::UrlRequired);
            }
            if token.is_empty() {
                return Err(ConfigError::TokenRequired);
            }
        }

        let interval = match env("MERIDIAN_INTERVAL").trim() {
            "" => DEFAULT_INTERVAL,
            raw => parse_interval(raw)?,
        };
        let live = parse_switch("MERIDIAN_LIVE", true)?;
        let logs = parse_switch("MERIDIAN_LOGS", false)?;
        let labels = parse_labels(&env("MERIDIAN_LABELS"))?;

        let machine_id = setting_or_file("MERIDIAN_MACHINE_ID", &MACHINE_ID_PATHS);
        if machine_id.is_empty() {
            return Err(ConfigError::NoMachineId);
        }
        let mut hostname = setting_or_file("MERIDIAN_HOSTNAME", &HOSTNAME_PATHS);
        if hostname.is_empty() {
            hostname = first_file(&[KERNEL_HOSTNAME]);
        }

        let docker_host = match env("DOCKER_HOST") {
            host if host.is_empty() => DEFAULT_DOCKER_HOST.to_owned(),
            host => host,
        };
        let state_dir = match env("MERIDIAN_STATE_DIR").trim() {
            "" => PathBuf::from(DEFAULT_STATE_DIR),
            dir => PathBuf::from(dir),
        };

        Ok(Self {
            url,
            token,
            pin,
            docker_host,
            interval,
            labels,
            machine_id,
            hostname,
            live,
            logs,
            state_dir,
        })
    }

    /// Whether the token and every report would cross the network in the
    /// clear: an `http` URL to anything but this machine.
    pub fn is_plain_http(&self) -> bool {
        let Ok(url) = Url::parse(&self.url) else {
            return false;
        };
        if url.scheme() != "http" {
            return false;
        }
        match url.host() {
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

/// A Go duration (`30s`, `1m`) or bare seconds (`30`), at least a second.
fn parse_interval(raw: &str) -> Result<Duration, ConfigError> {
    let interval = if let Ok(interval) = parse_go_duration(raw) {
        interval
    } else {
        let secs: i64 = raw
            .parse()
            .map_err(|_| ConfigError::Interval(raw.to_owned()))?;
        match u64::try_from(secs) {
            Ok(secs) => Duration::from_secs(secs),
            Err(_) => return Err(ConfigError::IntervalTooShort(format!("{secs}s"))),
        }
    };
    if interval < Duration::from_secs(1) {
        return Err(ConfigError::IntervalTooShort(format_duration(interval)));
    }
    Ok(interval)
}

/// An on/off variable in the spellings Go's `strconv.ParseBool` takes;
/// `default` when unset.
fn parse_switch(name: &'static str, default: bool) -> Result<bool, ConfigError> {
    match env(name).trim() {
        "" => Ok(default),
        "1" | "t" | "T" | "true" | "TRUE" | "True" => Ok(true),
        "0" | "f" | "F" | "false" | "FALSE" | "False" => Ok(false),
        value => Err(ConfigError::Switch {
            name,
            value: value.to_owned(),
        }),
    }
}

/// `region=sgp,provider=ovh`.
fn parse_labels(raw: &str) -> Result<BTreeMap<String, String>, ConfigError> {
    let mut labels = BTreeMap::new();
    for part in raw
        .split(',')
        .map(str::trim)
        .filter(|part| !part.is_empty())
    {
        let (key, value) = part
            .split_once('=')
            .map(|(key, value)| (key.trim(), value.trim()))
            .filter(|(key, _)| !key.is_empty())
            .ok_or_else(|| ConfigError::Label(part.to_owned()))?;
        labels.insert(key.to_owned(), value.to_owned());
    }
    Ok(labels)
}

/// The variable `name`, else the first of `paths` that has something in it.
fn setting_or_file(name: &str, paths: &[&str]) -> String {
    match env(name).trim() {
        "" => first_file(paths),
        value => value.to_owned(),
    }
}

fn first_file(paths: &[&str]) -> String {
    paths
        .iter()
        .filter_map(|path| fs::read_to_string(path).ok())
        .map(|text| text.trim().to_owned())
        .find(|text| !text.is_empty())
        .unwrap_or_default()
}
