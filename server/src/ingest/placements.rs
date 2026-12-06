//! What a server runs, as its snapshot says: one placement row per
//! container, written only where something a page shows changed.

use std::collections::{HashMap, HashSet};
use uuid::Uuid;

use meridian_proto::agent::snapshot::ContainerKind;
use meridian_proto::container::service_of_app;
use sqlx::PgConnection;

use super::snapshot::{Container, Snapshot};
use crate::desired;

/// The columns pages show, compared to decide which rows a snapshot
/// changes.
#[derive(Debug, PartialEq, Eq)]
struct Shown {
    name: String,
    kind: ContainerKind,
    service: Option<String>,
    image: Option<String>,
    version: Option<String>,
    state: Option<String>,
    health: Option<String>,
    service_id: Option<Uuid>,
    deployment_id: Option<Uuid>,
    started_at: Option<i64>,
}

/// A placement row as stored.
#[derive(sqlx::FromRow)]
struct Stored {
    container_id: String,
    name: String,
    #[sqlx(try_from = "String")]
    kind: ContainerKind,
    service_id: Option<Uuid>,
    service: Option<String>,
    image: Option<String>,
    version: Option<String>,
    state: Option<String>,
    health: Option<String>,
    started_at: Option<time::OffsetDateTime>,
    deployment_id: Option<Uuid>,
}

/// Records the snapshot's containers on `server`, and removes the ones it
/// no longer has unless the snapshot was cut short. Says whether any row
/// changed.
pub async fn record(
    db: &mut PgConnection,
    snapshot: &Snapshot,
    server: Uuid,
) -> Result<bool, sqlx::Error> {
    let services = service_ids(db, snapshot, server).await?;
    let before: HashMap<String, Shown> = sqlx::query_as::<_, Stored>(
        "SELECT container_id, name, kind, service_id, service, image, version, state,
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
            service: p.service,
            image: p.image,
            version: p.version,
            state: p.state,
            health: p.health,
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
        let service_id = container
            .service
            .as_ref()
            .filter(|_| container.kind == ContainerKind::App)
            .and_then(|service| services.get(service).copied());
        let next = Shown {
            name: container.name.clone(),
            kind: container.kind,
            service: container.service.clone(),
            image: Some(container.image.clone()).filter(|image| !image.is_empty()),
            version: container.version.clone(),
            state: container.state.clone(),
            health: container.health.clone(),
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
    server: Uuid,
    container: &Container,
    service_id: Option<Uuid>,
) -> Result<(), sqlx::Error> {
    let kind = container.kind.as_str();
    // Whole seconds, as the comparison in record reads them.
    let started_at = container
        .started_at
        .map(|t| t.replace_nanosecond(0).unwrap_or(t));
    sqlx::query(
        "INSERT INTO placements (server_id, container_id, name, kind, service_id, service,
           image, version, state, health, started_at, deployment_id)
         VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
         ON CONFLICT (server_id, container_id) DO UPDATE SET
           name = excluded.name, kind = excluded.kind, service_id = excluded.service_id,
           service = excluded.service, image = excluded.image,
           version = excluded.version, state = excluded.state, health = excluded.health,
           started_at = excluded.started_at, deployment_id = excluded.deployment_id",
    )
    .bind(server)
    .bind(&container.id)
    .bind(&container.name)
    .bind(kind)
    .bind(service_id)
    .bind(&container.service)
    .bind(Some(&container.image).filter(|image| !image.is_empty()))
    .bind(&container.version)
    .bind(&container.state)
    .bind(&container.health)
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
    server: Uuid,
) -> Result<HashMap<String, Uuid>, sqlx::Error> {
    let mut out = HashMap::new();
    for container in &snapshot.containers {
        let Some(service) = container.service.as_ref() else {
            continue;
        };
        if container.kind != ContainerKind::App || out.contains_key(service) {
            continue;
        }
        let Some(id) = service_of_app(service) else {
            continue;
        };
        let exists =
            sqlx::query_scalar::<_, bool>("SELECT EXISTS (SELECT 1 FROM services WHERE id = $1)")
                .bind(id)
                .fetch_one(&mut *db)
                .await?;
        if exists && desired::ran_on(&mut *db, server, id).await? {
            out.insert(service.clone(), id);
        }
    }
    Ok(out)
}
