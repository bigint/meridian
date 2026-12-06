//! The agent's own settings, read once from the environment. Where Meridian
//! is and Docker are meridian-node's: `meridian::Config` and `DockerHost`.

use std::collections::BTreeMap;
use std::fs;
use std::path::PathBuf;
use std::time::Duration;

use meridian_proto::agent::snapshot::{DEFAULT_INTERVAL, MAX_INTERVAL};
use meridian_proto::duration::{format_duration, parse_duration};

const DEFAULT_STATE_DIR: &str = "/var/lib/meridian-node";

/// Host files come first: inside meridian-node's container, `/etc/machine-id`
/// and the hostname are the container's own.
const MACHINE_ID_PATHS: [&str; 2] = ["/host/etc/machine-id", "/etc/machine-id"];
const HOSTNAME_PATHS: [&str; 1] = ["/host/etc/hostname"];
/// The kernel's hostname, the last resort: the container's.
const KERNEL_HOSTNAME: &str = "/proc/sys/kernel/hostname";

#[derive(Debug)]
pub struct Config {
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

/// A missing or malformed setting: a usage error.
#[derive(Debug, thiserror::Error)]
pub enum ConfigError {
    #[error("MERIDIAN_INTERVAL: {0:?} is not a duration")]
    Interval(String),
    #[error("MERIDIAN_INTERVAL must be at least 1s, got {0}")]
    IntervalTooShort(String),
    #[error("MERIDIAN_INTERVAL must be at most 24h, got {0}")]
    IntervalTooLong(String),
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
    /// Reads the environment.
    pub fn from_env() -> Result<Self, ConfigError> {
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

        let state_dir = match env("MERIDIAN_STATE_DIR").trim() {
            "" => PathBuf::from(DEFAULT_STATE_DIR),
            dir => PathBuf::from(dir),
        };

        Ok(Self {
            interval,
            labels,
            machine_id,
            hostname,
            live,
            logs,
            state_dir,
        })
    }
}

/// An environment variable, empty when unset or not UTF-8.
fn env(name: &str) -> String {
    std::env::var(name).unwrap_or_default()
}

/// A duration (`30s`, `1m`) or bare seconds (`30`), from a second to a day.
fn parse_interval(raw: &str) -> Result<Duration, ConfigError> {
    let interval = if let Ok(interval) = parse_duration(raw) {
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
    if interval > MAX_INTERVAL {
        return Err(ConfigError::IntervalTooLong(format_duration(interval)));
    }
    Ok(interval)
}

/// An on/off variable: `1` or `true`, `0` or `false`, in any case;
/// `default` when unset.
fn parse_switch(name: &'static str, default: bool) -> Result<bool, ConfigError> {
    match env(name).trim().to_ascii_lowercase().as_str() {
        "" => Ok(default),
        "1" | "true" => Ok(true),
        "0" | "false" => Ok(false),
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
