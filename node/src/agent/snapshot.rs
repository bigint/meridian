use std::collections::BTreeMap;

use futures_util::{StreamExt as _, stream};
use meridian_proto::agent::snapshot::{Container, Snapshot};
use meridian_proto::agent::telemetry::{SourceHealth, Table};
use meridian_proto::container::DEPLOYMENT_ID_LABEL;

use crate::agent::config::Config;
use crate::agent::containers::{classify, label_id};
use crate::agent::host;
use crate::docker::{DockerError, Engine};

const INSPECT_AT_ONCE: usize = 8;

#[derive(Debug, thiserror::Error)]
pub enum SnapshotError {
    #[error("docker")]
    Docker(#[from] DockerError),
    #[error("encode the snapshot")]
    Encode(#[from] serde_json::Error),
}

pub async fn take(
    docker: &Engine,
    config: &Config,
    agent_version: &str,
    collect: BTreeMap<Table, SourceHealth>,
) -> Result<Vec<u8>, SnapshotError> {
    let snapshot = Snapshot {
        agent_version: agent_version.to_owned(),
        machine_id: config.machine_id.clone(),
        hostname: config.hostname.clone(),
        labels: config.labels.clone(),
        containers: containers(docker).await?,
        collect,
        host: host::memory().await,
    };
    Ok(serde_json::to_vec(&snapshot)?)
}

async fn containers(docker: &Engine) -> Result<Vec<Container>, DockerError> {
    // The list only picks what to inspect; the report comes from the inspect.
    let ids = docker
        .list_all()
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
        // None: removed between the list and the inspect.
        let Some(inspected) = answer? else {
            continue;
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
            state: inspected.state.as_str().to_owned(),
            health: inspected.health.map(|health| health.as_str().to_owned()),
            started_at: Some(inspected.started_at).filter(|at| is_set(at)),
            deployment: label_id(&inspected.labels, DEPLOYMENT_ID_LABEL),
        });
    }
    out.sort_by(|a, b| a.name.cmp(&b.name));
    Ok(out)
}

/// Docker writes its zero time for a container that never started.
fn is_set(at: &str) -> bool {
    !at.is_empty() && !at.starts_with("0001-01-01")
}
