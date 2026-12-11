//! [`place`], [`repin`] and [`set_nodes`] are the only writers of `service_nodes`.

mod fleet;
mod placed;
mod targets;

use uuid::Uuid;

use sqlx::PgConnection;
use time::OffsetDateTime;

use crate::desired::Started;
use crate::ingest;
use crate::store::{self, Presence, Store};

pub(crate) use self::placed::{Placed, placed};

pub use self::fleet::Fleet;
pub(crate) use self::fleet::pins;
pub use self::targets::{Move, Targets};

#[derive(Debug, thiserror::Error)]
pub enum PlacementError {
    #[error("placement: there is no node to run the service on; add one from Servers")]
    NoNode,
    #[error("placement: no such service")]
    NoService,
    #[error("placement")]
    Store(#[from] sqlx::Error),
}

pub async fn place(store: &Store, service_id: Uuid) -> Result<Vec<Uuid>, PlacementError> {
    let mut conn = store.read().acquire().await?;
    if let Settled::Yes(targets) = settled(&mut conn, service_id).await? {
        return Ok(targets);
    }
    drop(conn);
    let mut tx = store.write().await?;
    // Read again under the lock: another writer may have pinned it since.
    let (mut fleet, svc) = match settled(&mut tx, service_id).await? {
        Settled::Yes(targets) => return Ok(targets),
        Settled::No(fleet, svc) => (*fleet, svc),
    };
    store.presence().overlay_all(&mut fleet.nodes);
    let node = pin(&mut tx, &fleet, &svc, store::now()).await?;
    tx.commit().await?;
    Ok(vec![node])
}

enum Settled {
    Yes(Vec<Uuid>),
    /// It needs a pin: here is what was read to choose one.
    No(Box<Fleet>, Placed),
}

async fn settled(conn: &mut PgConnection, service_id: Uuid) -> Result<Settled, PlacementError> {
    let fleet = Fleet::load(&mut *conn).await?;
    let svc = placed(&mut *conn, Some(&[service_id]))
        .await?
        .pop()
        .ok_or(PlacementError::NoService)?;
    if fleet.nodes.is_empty() {
        return Err(PlacementError::NoNode);
    }
    if svc.needs_pin(&fleet) {
        return Ok(Settled::No(Box::new(fleet), svc));
    }
    Ok(Settled::Yes(svc.targets(&fleet)))
}

/// Pins again the services with no node left, or whose every node is dead.
pub async fn repin(
    store: &Store,
    now: OffsetDateTime,
    started: Started,
) -> Result<u64, PlacementError> {
    let mut conn = store.read().acquire().await?;
    let mut fleet = Fleet::load(&mut conn).await?;
    store.presence().overlay_all(&mut fleet.nodes);
    fleet.mark_dead(now, started);
    let any = placed(&mut conn, None)
        .await?
        .iter()
        .any(|s| s.needs_pin(&fleet));
    drop(conn);
    if !any {
        return Ok(0);
    }
    let mut tx = store.write().await?;
    let moved = repin_tx(&mut tx, store.presence(), now, started).await?;
    tx.commit().await?;
    Ok(moved)
}

async fn repin_tx(
    conn: &mut PgConnection,
    presence: &Presence,
    now: OffsetDateTime,
    started: Started,
) -> Result<u64, PlacementError> {
    let mut fleet = Fleet::load(&mut *conn).await?;
    presence.overlay_all(&mut fleet.nodes);
    fleet.mark_dead(now, started);
    let mut moved = 0;
    for svc in placed(&mut *conn, None).await? {
        if svc.needs_pin(&fleet) {
            let to = pin(&mut *conn, &fleet, &svc, now).await?;
            tracing::info!(service_id = %svc.id, server_id = %to, "placement: moved a service off nodes that are gone");
            moved += 1;
        }
    }
    Ok(moved)
}

// A volume's data stays on the old node: it starts empty on the new one.
async fn pin(
    conn: &mut PgConnection,
    fleet: &Fleet,
    svc: &Placed,
    now: OffsetDateTime,
) -> Result<Uuid, PlacementError> {
    // max_by_key keeps the last of equals, so walk from the highest id down.
    let best = fleet
        .nodes
        .iter()
        .rev()
        .max_by_key(|n| {
            (
                !fleet.dead.contains(&n.id),
                !ingest::stale(n, now),
                n.memory_free.unwrap_or(0),
            )
        })
        .ok_or(PlacementError::NoNode)?;
    sqlx::query("DELETE FROM service_nodes WHERE service_id = $1")
        .bind(svc.id)
        .execute(&mut *conn)
        .await?;
    sqlx::query("INSERT INTO service_nodes (service_id, server_id) VALUES ($1, $2)")
        .bind(svc.id)
        .bind(best.id)
        .execute(&mut *conn)
        .await?;
    sqlx::query(
        "UPDATE deployments SET nodes = ARRAY[$2]::uuid[]
         WHERE service_id = $1 AND status IN ('deploying', 'active')
           AND (nodes IS NULL OR NOT nodes && $3)",
    )
    .bind(svc.id)
    .bind(best.id)
    .bind(fleet.live_ids())
    .execute(&mut *conn)
    .await?;
    sqlx::query("UPDATE services SET updated_at = $1 WHERE id = $2")
        .bind(now)
        .bind(svc.id)
        .execute(&mut *conn)
        .await?;
    Ok(best.id)
}

pub async fn set_nodes(
    conn: &mut PgConnection,
    service: Uuid,
    nodes: &[Uuid],
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let nodes = sqlx::query_scalar::<_, Uuid>(
        "SELECT id FROM servers WHERE id = ANY($1) AND deleted_at IS NULL ORDER BY id",
    )
    .bind(nodes)
    .fetch_all(&mut *conn)
    .await?;
    if nodes.is_empty() || nodes == named(conn, service).await? {
        return Ok(());
    }
    sqlx::query("DELETE FROM service_nodes WHERE service_id = $1")
        .bind(service)
        .execute(&mut *conn)
        .await?;
    sqlx::query("INSERT INTO service_nodes (service_id, server_id) SELECT $1, unnest($2::uuid[])")
        .bind(service)
        .bind(&nodes)
        .execute(&mut *conn)
        .await?;
    sqlx::query("UPDATE services SET updated_at = $1 WHERE id = $2")
        .bind(now)
        .bind(service)
        .execute(&mut *conn)
        .await?;
    Ok(())
}

async fn named(conn: &mut PgConnection, service: Uuid) -> Result<Vec<Uuid>, sqlx::Error> {
    sqlx::query_scalar::<_, Uuid>(
        "SELECT server_id FROM service_nodes WHERE service_id = $1 ORDER BY server_id",
    )
    .bind(service)
    .fetch_all(conn)
    .await
}
