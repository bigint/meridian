use std::collections::BTreeMap;
use std::fs;

/// Host files first: inside the container, `/etc/machine-id` is the container's own.
const MACHINE_ID_PATHS: [&str; 2] = ["/host/etc/machine-id", "/etc/machine-id"];
const HOSTNAME_PATHS: [&str; 2] = ["/host/etc/hostname", KERNEL_HOSTNAME];
const KERNEL_HOSTNAME: &str = "/proc/sys/kernel/hostname";

#[derive(Debug)]
pub struct Config {
    pub labels: BTreeMap<String, String>,
    pub machine_id: String,
    pub hostname: String,
}

#[derive(Debug, thiserror::Error)]
pub enum ConfigError {
    #[error("MERIDIAN_LABELS: {0:?} is not key=value")]
    Label(String),
    #[error("no machine id: mount the host's /etc/machine-id at /host/etc/machine-id")]
    NoMachineId,
}

impl Config {
    pub fn from_env() -> Result<Self, ConfigError> {
        let labels = parse_labels(&std::env::var("MERIDIAN_LABELS").unwrap_or_default())?;
        let machine_id = first_file(&MACHINE_ID_PATHS);
        if machine_id.is_empty() {
            return Err(ConfigError::NoMachineId);
        }
        Ok(Self {
            labels,
            machine_id,
            hostname: first_file(&HOSTNAME_PATHS),
        })
    }
}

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

fn first_file(paths: &[&str]) -> String {
    paths
        .iter()
        .filter_map(|path| fs::read_to_string(path).ok())
        .map(|text| text.trim().to_owned())
        .find(|text| !text.is_empty())
        .unwrap_or_default()
}
