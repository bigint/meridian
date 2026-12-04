//! The snapshot: the server's Meridian containers as Docker inspects them,
//! encoded under Meridian's size cap.

use std::collections::BTreeMap;

use meridian_proto::agent::snapshot::{Container, MAX_SNAPSHOT_BYTES, Snapshot};
use meridian_proto::agent::telemetry::{SourceHealth, Table};

use crate::agent::config::Config;
use crate::agent::containers::{classify, label_ids};
use crate::agent::docker::{Docker, DockerError};
use crate::agent::host;

/// What Docker reports for a time never set.
const DOCKER_ZERO_TIME: &str = "0001-01-01";

#[derive(Debug, thiserror::Error)]
pub enum SnapshotError {
    #[error("docker")]
    Docker(#[from] DockerError),
    #[error("encode the snapshot")]
    Encode(#[from] serde_json::Error),
    #[error("snapshot exceeds {MAX_SNAPSHOT_BYTES} bytes even without containers")]
    TooLarge,
}

/// A snapshot, encoded.
pub struct Encoded {
    pub body: Vec<u8>,
    /// Containers were dropped to fit.
    pub truncated: bool,
    /// How many containers there were before any were dropped.
    pub containers: usize,
}

/// Lists every container, keeps Meridian's, and inspects each for its image,
/// state, health and start time; reads the host's memory; then encodes the
/// snapshot under the cap.
pub async fn take(
    docker: &Docker,
    config: &Config,
    agent_version: &str,
    collect: BTreeMap<Table, SourceHealth>,
) -> Result<Encoded, SnapshotError> {
    let containers = containers(docker).await?;
    let count = containers.len();
    let snapshot = Snapshot {
        agent_version: agent_version.to_owned(),
        machine_id: config.machine_id.clone(),
        hostname: config.hostname.clone(),
        interval_seconds: interval_seconds(config.interval),
        labels: config.labels.clone(),
        containers,
        truncated: false,
        collect,
        host: host::memory().await,
    };
    let (body, truncated) = encode_capped(snapshot, MAX_SNAPSHOT_BYTES)?;
    Ok(Encoded {
        body,
        truncated,
        containers: count,
    })
}

async fn containers(docker: &Docker) -> Result<Vec<Container>, DockerError> {
    let mut out = Vec::new();
    for listed in docker.list().await? {
        // The list only decides what to inspect; what is reported comes from
        // the inspect.
        if classify(&listed.name, &listed.labels).is_none() {
            continue;
        }
        let inspected = match docker.inspect(&listed.id).await {
            Ok(inspected) => inspected,
            // Removed between the list and the inspect.
            Err(DockerError::NotFound) => continue,
            Err(err) => return Err(err),
        };
        let Some(class) = classify(&inspected.name, &inspected.labels) else {
            continue;
        };
        let started_at = if inspected.started_at.starts_with(DOCKER_ZERO_TIME) {
            String::new()
        } else {
            inspected.started_at
        };
        out.push(Container {
            id: inspected.id,
            name: inspected.name,
            image: inspected.image,
            service: class.service,
            role: class.role,
            version: class.version,
            kind: class.kind,
            state: inspected.status,
            health: inspected.health,
            started_at,
            deployment: label_ids(&inspected.labels).deployment,
        });
    }
    out.sort_by(|a, b| a.name.cmp(&b.name));
    Ok(out)
}

/// The interval as Meridian is told it: whole seconds, at least 1.
fn interval_seconds(interval: std::time::Duration) -> u64 {
    let rounded = interval.as_secs() + u64::from(interval.subsec_millis() >= 500);
    rounded.max(1)
}

/// `snapshot` as JSON, dropping containers from the end until it fits in
/// `limit` bytes.
fn encode_capped(mut snapshot: Snapshot, limit: usize) -> Result<(Vec<u8>, bool), SnapshotError> {
    let body = serde_json::to_vec(&snapshot)?;
    if body.len() <= limit {
        return Ok((body, false));
    }
    let all = std::mem::take(&mut snapshot.containers);
    snapshot.truncated = true;
    let mut encode = |n: usize| -> Result<Vec<u8>, SnapshotError> {
        snapshot.containers = all[..n].to_vec();
        Ok(serde_json::to_vec(&snapshot)?)
    };
    // The fewest containers that don't fit, by bisection: every count below
    // it fits.
    let (mut fits, mut too_many) = (0, all.len());
    if encode(0)?.len() > limit {
        return Err(SnapshotError::TooLarge);
    }
    while too_many - fits > 1 {
        let mid = fits + (too_many - fits) / 2;
        if encode(mid)?.len() <= limit {
            fits = mid;
        } else {
            too_many = mid;
        }
    }
    Ok((encode(fits)?, true))
}
