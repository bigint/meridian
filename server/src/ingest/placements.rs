//! What a server runs, as its snapshot says: one placement row per
//! container, written only where something a page shows changed.

use std::collections::{HashMap, HashSet};

use meridian_proto::agent::snapshot::ContainerKind;
use meridian_proto::container::service_of_app;
use sqlx::PgConnection;

use super::snapshot::{Container, Snapshot};
use crate::desired;

/// The columns pages show, compared to decide which rows a snapshot
/// changes. Absent text compares as empty, as it reads on a page.
#[derive(Debug, PartialEq, Eq)]
struct Shown {
    name: String,
    kind: String,
    service: String,
    role: String,
    image: String,
    version: String,
    state: String,
    health: String,
    service_id: Option<i64>,
    deployment_id: Option<i64>,
    started_at: Option<i64>,
}

/// A placement row as stored.
#[derive(sqlx::FromRow)]
struct Stored {
    container_id: String,
    name: String,
    kind: String,
    service_id: Option<i64>,
    service: Option<String>,
    role: Option<String>,
    image: Option<String>,
    version: Option<String>,
    state: Option<String>,
    health: Option<String>,
    started_at: Option<time::OffsetDateTime>,
    deployment_id: Option<i64>,
}

/// Records the snapshot's containers on `server`, and removes the ones it
/// no longer has unless the snapshot was cut short. Says whether any row
/// changed.
pub async fn record(
    db: &mut PgConnection,
    snapshot: &Snapshot,
    server: i64,
) -> Result<bool, sqlx::Error> {
    let services = service_ids(db, snapshot, server).await?;
    let before: HashMap<String, Shown> = sqlx::query_as::<_, Stored>(
        "SELECT container_id, name, kind, service_id, service, role, image, version, state,
           health, started_at, deployment_id
         FROM placements WHERE server_id = $1",
    )
    .bind(server)
    .fetch_all(&mut *db)
    .await?
    .into_iter()
    .map(|p| {
        let shown = Shown {
            name: p.name,
            kind: p.kind,
            service: p.service.unwrap_or_default(),
            role: p.role.unwrap_or_default(),
            image: p.image.unwrap_or_default(),
            version: p.version.unwrap_or_default(),
            state: p.state.unwrap_or_default(),
            health: p.health.unwrap_or_default(),
            service_id: p.service_id,
            deployment_id: p.deployment_id,
            started_at: p.started_at.map(time::OffsetDateTime::unix_timestamp),
        };
        (p.container_id, shown)
    })
    .collect();

    let mut changed = false;
    let mut seen = HashSet::new();
    for container in &snapshot.containers {
        if container.id.is_empty() || !seen.insert(container.id.as_str()) {
            continue;
        }
        let service_id = (container.kind == ContainerKind::App)
            .then(|| services.get(&container.service).copied())
            .flatten();
        let next = Shown {
            name: container.name.clone(),
            kind: container.kind.as_str().to_owned(),
            service: present(&container.service).unwrap_or_default().to_owned(),
            role: present(&container.role).unwrap_or_default().to_owned(),
            image: container.image.clone(),
            version: present(&container.version).unwrap_or_default().to_owned(),
            state: present(&container.state).unwrap_or_default().to_owned(),
            health: present(&container.health).unwrap_or_default().to_owned(),
            service_id,
            deployment_id: container.deployment,
            started_at: container
                .started_at
                .map(time::OffsetDateTime::unix_timestamp),
        };
        if before.get(&container.id) == Some(&next) {
            continue;
        }
        upsert(db, server, container, service_id).await?;
        changed = true;
    }

    if !snapshot.truncated {
        for gone in before.keys().filter(|id| !seen.contains(id.as_str())) {
            sqlx::query("DELETE FROM placements WHERE server_id = $1 AND container_id = $2")
                .bind(server)
                .bind(gone)
                .execute(&mut *db)
                .await?;
            changed = true;
        }
    }
    Ok(changed)
}

async fn upsert(
    db: &mut PgConnection,
    server: i64,
    container: &Container,
    service_id: Option<i64>,
) -> Result<(), sqlx::Error> {
    let kind = container.kind.as_str();
    let service = present(&container.service);
    let role = present(&container.role);
    let version = present(&container.version);
    let state = present(&container.state);
    let health = present(&container.health);
    // Whole seconds, as the comparison in record reads them.
    let started_at = container
        .started_at
        .map(|t| t.replace_nanosecond(0).unwrap_or(t));
    sqlx::query(
        "INSERT INTO placements (server_id, container_id, name, kind, service_id, service, role,
           image, version, state, health, started_at, deployment_id)
         VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
         ON CONFLICT (server_id, container_id) DO UPDATE SET
           name = excluded.name, kind = excluded.kind, service_id = excluded.service_id,
           service = excluded.service, role = excluded.role, image = excluded.image,
           version = excluded.version, state = excluded.state, health = excluded.health,
           started_at = excluded.started_at, deployment_id = excluded.deployment_id",
    )
    .bind(server)
    .bind(&container.id)
    .bind(&container.name)
    .bind(kind)
    .bind(service_id)
    .bind(service)
    .bind(role)
    .bind(&container.image)
    .bind(version)
    .bind(state)
    .bind(health)
    .bind(started_at)
    .bind(container.deployment)
    .execute(db)
    .await?;
    Ok(())
}

/// For each app container of one of Meridian's services (meridian-node names it
/// `svc-<id>`) whose service still exists and runs on `server`, or did (see
/// [`desired::ran_on`]), that service's id, by the container's service label.
/// The label is the node's word only: a container claiming a service placed
/// elsewhere is kept with no service, so it never shows, or streams logs,
/// under that service.
async fn service_ids(
    db: &mut PgConnection,
    snapshot: &Snapshot,
    server: i64,
) -> Result<HashMap<String, i64>, sqlx::Error> {
    let mut out = HashMap::new();
    for container in &snapshot.containers {
        if container.kind != ContainerKind::App || out.contains_key(&container.service) {
            continue;
        }
        let Some(id) = service_of_app(&container.service) else {
            continue;
        };
        let exists =
            sqlx::query_scalar::<_, bool>("SELECT EXISTS (SELECT 1 FROM services WHERE id = $1)")
                .bind(id)
                .fetch_one(&mut *db)
                .await?;
        if exists && desired::ran_on(&mut *db, server, id).await? {
            out.insert(container.service.clone(), id);
        }
    }
    Ok(out)
}

/// Text worth keeping: blank text is kept as absent.
fn present(text: &str) -> Option<&str> {
    (!text.trim().is_empty()).then_some(text)
}
