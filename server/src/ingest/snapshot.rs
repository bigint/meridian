//! A snapshot as Meridian keeps it. The body is `meridian-proto`'s
//! [`Snapshot`](meridian_proto::agent::snapshot::Snapshot), from a machine
//! Meridian doesn't control, so what is kept of it is cut to size and
//! checked; a body that isn't one is refused.

use meridian_proto::agent::snapshot::{self as wire, ContainerKind, MAX_CONTAINERS, MAX_INTERVAL};
use serde_json::{Map, Value};
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;
use uuid::Uuid;

use crate::servers::Labels;

/// What the agent is told when its body isn't JSON at all.
const NOT_JSON: &str = "Body must be JSON";

const MAX_LABELS: usize = 32;
/// The most of an agent's collect report that is kept, in bytes.
const MAX_COLLECT_BYTES: usize = 8 << 10;
const STATES: [&str; 7] = [
    "created",
    "running",
    "paused",
    "restarting",
    "removing",
    "exited",
    "dead",
];

/// One container as kept: never its environment, command or mounts.
#[derive(Clone, Debug)]
pub struct Container {
    pub id: String,
    pub name: String,
    pub image: String,
    pub service: Option<String>,
    pub version: Option<String>,
    pub kind: ContainerKind,
    /// One of Docker's states.
    pub state: Option<String>,
    pub health: Option<String>,
    pub started_at: Option<OffsetDateTime>,
    /// The `meridian.deployment` label of an app container.
    pub deployment: Option<Uuid>,
}

/// What one agent saw on one server at one moment.
#[derive(Clone, Debug)]
pub struct Snapshot {
    pub machine_id: String,
    pub hostname: String,
    pub agent_version: String,
    /// The agent's interval in seconds before jitter, when it is from 1 to
    /// [`MAX_INTERVAL`].
    pub interval: Option<i64>,
    pub truncated: bool,
    /// The first 32 labels, by key.
    pub labels: Vec<(String, String)>,
    pub containers: Vec<Container>,
    /// Free memory in bytes, when the agent could read the host's.
    pub memory_free: Option<i64>,
    /// The agent's report on what it ships, a JSON object.
    pub collect: Option<Map<String, Value>>,
    containers_sent: usize,
}

/// Why a body isn't a snapshot.
#[derive(Debug, thiserror::Error)]
pub enum Unreadable {
    #[error("snapshot body isn't JSON")]
    NotJson,
    #[error("snapshot body isn't a snapshot")]
    NotSnapshot(#[source] serde_json::Error),
}

impl Unreadable {
    /// What the agent is told.
    pub fn message(&self) -> String {
        match self {
            Self::NotJson => NOT_JSON.to_owned(),
            Self::NotSnapshot(err) => format!("Snapshot couldn't be read: {err}"),
        }
    }
}

impl Snapshot {
    /// Reads a body.
    pub fn parse(body: &[u8]) -> Result<Self, Unreadable> {
        let sent = serde_json::from_slice::<wire::Snapshot>(body).map_err(|err| {
            if err.is_data() {
                Unreadable::NotSnapshot(err)
            } else {
                Unreadable::NotJson
            }
        })?;
        Ok(Self::from(sent))
    }

    /// Why the snapshot is refused, if it is. The token is checked
    /// separately, against the store.
    pub fn problems(&self) -> Vec<String> {
        let mut problems = Vec::new();
        if self.machine_id.is_empty() {
            problems.push("Machine can't be blank".to_owned());
        }
        if self.hostname.is_empty() {
            problems.push("Hostname can't be blank".to_owned());
        } else if !is_host(&self.hostname) {
            problems.push("Hostname must be a host name".to_owned());
        }
        if self.containers_sent > MAX_CONTAINERS {
            problems.push(format!("Containers has more than {MAX_CONTAINERS}"));
        }
        problems
    }

    /// A label's value, if the agent sent it.
    pub fn label(&self, key: &str) -> Option<&str> {
        self.labels
            .iter()
            .find(|(k, _)| k == key)
            .map(|(_, v)| v.as_str())
    }

    /// The labels as kept.
    pub fn label_map(&self) -> Labels {
        self.labels.iter().cloned().collect()
    }

    /// The server's place from its `lat` and `lng` labels, when both are
    /// numbers in range.
    pub fn location(&self) -> Option<(f64, f64)> {
        let number = |key| {
            self.label(key)?
                .trim()
                .parse::<f64>()
                .ok()
                .filter(|n| n.is_finite())
        };
        let (lat, lng) = (number("lat")?, number("lng")?);
        ((-90.0..=90.0).contains(&lat) && (-180.0..=180.0).contains(&lng)).then_some((lat, lng))
    }
}

impl From<wire::Snapshot> for Snapshot {
    fn from(sent: wire::Snapshot) -> Self {
        let memory_free = sent
            .host
            .filter(|host| host.memory_total > 0 && host.memory_used <= host.memory_total)
            .and_then(|host| i64::try_from(host.memory_total - host.memory_used).ok());
        let collect = (!sent.collect.is_empty())
            .then(|| serde_json::to_vec(&sent.collect).ok())
            .flatten()
            .filter(|json| json.len() <= MAX_COLLECT_BYTES)
            .and_then(|json| serde_json::from_slice(&json).ok());
        Self {
            machine_id: first(&sent.machine_id, 128).trim().to_owned(),
            hostname: first(&sent.hostname, 255).trim().to_owned(),
            agent_version: first(&sent.agent_version, 64).to_owned(),
            interval: Some(sent.interval_seconds)
                .filter(|n| (1..=MAX_INTERVAL.as_secs()).contains(n))
                .and_then(|n| i64::try_from(n).ok()),
            truncated: sent.truncated,
            labels: sent
                .labels
                .into_iter()
                .take(MAX_LABELS)
                .map(|(k, v)| (first(&k, 64).to_owned(), first(&v, 128).to_owned()))
                .collect(),
            containers_sent: sent.containers.len(),
            containers: sent
                .containers
                .into_iter()
                .take(MAX_CONTAINERS)
                .map(container)
                .collect(),
            memory_free,
            collect,
        }
    }
}

/// A host name a snapshot may report, as a server's name: a DNS name or an
/// IP, starting with a letter or digit, then letters, digits, `.`, `_`, `:`
/// and `-`, 253 at most. No spaces, quotes, brackets or commas.
fn is_host(host: &str) -> bool {
    let bytes = host.as_bytes();
    (1..=253).contains(&bytes.len())
        && bytes[0].is_ascii_alphanumeric()
        && bytes[1..]
            .iter()
            .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'.' | b'_' | b':' | b'-'))
}

fn container(sent: wire::Container) -> Container {
    Container {
        id: first(&sent.id, 64).to_owned(),
        name: first(&sent.name, 255).to_owned(),
        image: first(&sent.image, 255).to_owned(),
        service: given(sent.service.as_deref(), 128),
        version: given(sent.version.as_deref(), 128),
        kind: sent.kind,
        state: Some(sent.state).filter(|state| STATES.contains(&state.as_str())),
        health: given(sent.health.as_deref(), 16),
        started_at: sent
            .started_at
            .and_then(|at| OffsetDateTime::parse(&at, &Rfc3339).ok()),
        deployment: sent.deployment.filter(|_| sent.kind == ContainerKind::App),
    }
}

/// The first `n` characters of `s`, when it has any.
fn given(s: Option<&str>, n: usize) -> Option<String> {
    s.map(|s| first(s, n))
        .filter(|s| !s.trim().is_empty())
        .map(str::to_owned)
}

/// The first `n` characters (not bytes) of `s`.
fn first(s: &str, n: usize) -> &str {
    s.char_indices().nth(n).map_or(s, |(at, _)| &s[..at])
}
