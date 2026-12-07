//! The snapshot: the server's Meridian containers as Docker inspects them,
//! encoded under Meridian's size cap.

use std::collections::BTreeMap;

use futures_util::{StreamExt as _, stream};
use meridian_proto::agent::snapshot::{Container, DEFAULT_INTERVAL, MAX_SNAPSHOT_BYTES, Snapshot};
use meridian_proto::agent::telemetry::{SourceHealth, Table};
use meridian_proto::container::DEPLOYMENT_ID_LABEL;

use crate::agent::config::Config;
use crate::agent::containers::{classify, label_id};
use crate::agent::docker::{Docker, DockerError};
use crate::agent::host;

/// Containers inspected at once.
const INSPECT_AT_ONCE: usize = 8;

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
        interval_seconds: DEFAULT_INTERVAL.as_secs(),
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
    // The list only decides what to inspect; what is reported comes from
    // the inspect.
    let ids = docker
        .list()
        .await?
        .into_iter()
        .filter(|listed| classify(&listed.labels).is_some())
        .map(|listed| listed.id);
    let answers: Vec<_> = stream::iter(ids)
        .map(|id| async move { docker.inspect(&id).await })
        .buffer_unordered(INSPECT_AT_ONCE)
        .collect()
        .await;
    let mut out = Vec::new();
    for answer in answers {
        let inspected = match answer {
            Ok(inspected) => inspected,
            // Removed between the list and the inspect.
            Err(DockerError::NotFound) => continue,
            Err(err) => return Err(err),
        };
        let Some(class) = classify(&inspected.labels) else {
            continue;
        };
        out.push(Container {
            id: inspected.id,
            name: inspected.name,
            image: inspected.image,
            service: class.service,
            version: class.version,
            kind: class.kind,
            state: inspected.status,
            health: inspected.health,
            started_at: inspected.started_at,
            deployment: label_id(&inspected.labels, DEPLOYMENT_ID_LABEL),
        });
    }
    out.sort_by(|a, b| a.name.cmp(&b.name));
    Ok(out)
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
