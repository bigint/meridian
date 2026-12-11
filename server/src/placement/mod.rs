//! [`place`], [`repin`] and [`set_nodes`] are the only writers of `service_nodes`.

mod fleet;
mod placed;
mod regions;
mod targets;

use uuid::Uuid;

use sqlx::PgConnection;
use time::OffsetDateTime;

use crate::desired::Started;
use crate::store::{self, Presence, Store};

use self::placed::Plan;
pub(crate) use self::placed::{Placed, placed};

pub use self::fleet::Fleet;
pub(crate) use self::fleet::pins;
pub(crate) use self::regions::{Want, choose, set_wants, wants};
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

/// A service never placed gets one copy in the region with the most servers, and asks for that
/// region from then on.
pub async fn place(store: &Store, service_id: Uuid) -> Result<Vec<Uuid>, PlacementError> {
    let now = store::now();
    let mut conn = store.read().acquire().await?;
    if let Some(targets) = settled(&mut conn, service_id, now).await? {
        return Ok(targets);
    }
    drop(conn);
    let mut tx = store.write().await?;
    // Read again under the lock: another writer may have placed it since.
    if let Some(targets) = settled(&mut tx, service_id, now).await? {
        return Ok(targets);
    }
    let mut fleet = Fleet::load(&mut tx).await?;
    store.presence().overlay_all(&mut fleet.nodes);
    fleet.mark_stale(now);
    let svc = placed(&mut tx, Some(&[service_id]))
        .await?
        .pop()
        .ok_or(PlacementError::NoService)?;
    let Some(plan) = svc.plan(&fleet) else {
        return Ok(svc.targets(&fleet));
    };
    let targets = carry(&mut tx, &fleet, &svc, plan, now).await?;
    tx.commit().await?;
    Ok(targets)
}

async fn settled(
    conn: &mut PgConnection,
    service_id: Uuid,
    now: OffsetDateTime,
) -> Result<Option<Vec<Uuid>>, PlacementError> {
    let mut fleet = Fleet::load(&mut *conn).await?;
    fleet.mark_stale(now);
    let svc = placed(&mut *conn, Some(&[service_id]))
        .await?
        .pop()
        .ok_or(PlacementError::NoService)?;
    if fleet.nodes.is_empty() {
        return Err(PlacementError::NoNode);
    }
    match svc.plan(&fleet) {
        None => Ok(Some(svc.targets(&fleet))),
        Some(Plan::Stuck) => Err(PlacementError::NoNode),
        Some(_) => Ok(None),
    }
}

/// Places again each service whose copies aren't where its regions say: a copy on a dead server
/// moves to another in its region, and one on a server that left its region moves into it.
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
        match svc.plan(&fleet) {
            None | Some(Plan::Stuck) => {}
            Some(Plan::Keep(want)) => {
                tracing::info!(service_id = %svc.id, region = %want.region, "placement: a volume's server moved region; the service runs there now");
                carry(&mut *conn, &fleet, &svc, Plan::Keep(want), now).await?;
            }
            Some(plan) => {
                let to = carry(&mut *conn, &fleet, &svc, plan, now).await?;
                tracing::info!(service_id = %svc.id, servers = ?to, "placement: moved a service's copies");
                moved += 1;
            }
        }
    }
    Ok(moved)
}

/// Stores what the plan says and returns the servers the service runs on.
async fn carry(
    conn: &mut PgConnection,
    fleet: &Fleet,
    svc: &Placed,
    plan: Plan,
    now: OffsetDateTime,
) -> Result<Vec<Uuid>, PlacementError> {
    match plan {
        Plan::Stuck => Err(PlacementError::NoNode),
        Plan::Keep(want) => {
            set_wants(&mut *conn, svc.id, &[want]).await?;
            sqlx::query("UPDATE services SET updated_at = $1 WHERE id = $2")
                .bind(now)
                .bind(svc.id)
                .execute(&mut *conn)
                .await?;
            Ok(svc.targets(fleet))
        }
        Plan::Move { wants, to } => {
            if let Some(wants) = wants {
                set_wants(&mut *conn, svc.id, &wants).await?;
            }
            apply_targets(&mut *conn, fleet, svc, &to, now).await?;
            Ok(to)
        }
    }
}

/// A volume's data stays on the old node: it starts empty on the new one. The deployment that runs
/// takes the servers too; another only when none of its own is alive.
async fn apply_targets(
    conn: &mut PgConnection,
    fleet: &Fleet,
    svc: &Placed,
    targets: &[Uuid],
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query("DELETE FROM service_nodes WHERE service_id = $1")
        .bind(svc.id)
        .execute(&mut *conn)
        .await?;
    sqlx::query("INSERT INTO service_nodes (service_id, server_id) SELECT $1, unnest($2::uuid[])")
        .bind(svc.id)
        .bind(targets)
        .execute(&mut *conn)
        .await?;
    sqlx::query(
        "UPDATE deployments SET nodes = $2
         WHERE service_id = $1 AND status IN ('deploying', 'active')
           AND (id = $3 OR nodes IS NULL OR NOT nodes && $4)",
    )
    .bind(svc.id)
    .bind(targets)
    .bind(svc.current)
    .bind(fleet.live_ids())
    .execute(&mut *conn)
    .await?;
    sqlx::query("UPDATE services SET updated_at = $1 WHERE id = $2")
        .bind(now)
        .bind(svc.id)
        .execute(&mut *conn)
        .await?;
    Ok(())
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
