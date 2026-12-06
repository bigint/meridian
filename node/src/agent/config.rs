//! The agent's own settings, read once from the environment. Where Meridian
//! is, is meridian-node's: `meridian::Config`.

use std::collections::BTreeMap;
use std::fs;

/// Host files come first: inside meridian-node's container, `/etc/machine-id`
/// and the hostname are the container's own.
const MACHINE_ID_PATHS: [&str; 2] = ["/host/etc/machine-id", "/etc/machine-id"];
const HOSTNAME_PATHS: [&str; 2] = ["/host/etc/hostname", KERNEL_HOSTNAME];
/// The kernel's hostname, the last resort: the container's.
const KERNEL_HOSTNAME: &str = "/proc/sys/kernel/hostname";

#[derive(Debug)]
pub struct Config {
    /// `MERIDIAN_LABELS`, such as `region=sgp,provider=ovh`.
    pub labels: BTreeMap<String, String>,
    pub machine_id: String,
    pub hostname: String,
    /// Tail container logs over the live line, and collect metrics, logs
    /// and requests for Meridian's history while it asks.
    pub logs: bool,
}

/// A missing or malformed setting.
#[derive(Debug, thiserror::Error)]
pub enum ConfigError {
    #[error("MERIDIAN_LABELS: {0:?} is not key=value")]
    Label(String),
    #[error("no machine id: mount the host's /etc/machine-id at /host/etc/machine-id")]
    NoMachineId,
}

impl Config {
    /// Reads the environment and the host's files; `logs` turns container
    /// logs on.
    pub fn from_env(logs: bool) -> Result<Self, ConfigError> {
        let labels = parse_labels(&std::env::var("MERIDIAN_LABELS").unwrap_or_default())?;
        let machine_id = first_file(&MACHINE_ID_PATHS);
        if machine_id.is_empty() {
            return Err(ConfigError::NoMachineId);
        }
        Ok(Self {
            labels,
            machine_id,
            hostname: first_file(&HOSTNAME_PATHS),
            logs,
        })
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

/// What the first of `paths` that has something in it holds, trimmed.
fn first_file(paths: &[&str]) -> String {
    paths
        .iter()
        .filter_map(|path| fs::read_to_string(path).ok())
        .map(|text| text.trim().to_owned())
        .find(|text| !text.is_empty())
        .unwrap_or_default()
}
