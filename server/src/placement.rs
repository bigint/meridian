//! Where services run: their target nodes. A service runs on the nodes
//! `service_nodes` names for it, the live ones: one by default, which
//! [`place`] picks on its first deploy, or more, picked in its settings, to
//! run it in several places. A service whose current deployment has a
//! volume runs on one node, the first it names: its data lives there.
//!
//! A service that is deploying and names no live node (it never ran, or
//! every node it named was deleted) is placed on one (see [`pin`]).
//!
//! Desired state, settling deployments, the board and the API all read
//! targets from here; [`place`], [`repin`] and the service's settings are
//! the only writers of `service_nodes`.

use std::collections::{HashMap, HashSet};
use uuid::Uuid;

use sqlx::PgConnection;
use time::OffsetDateTime;

use crate::ingest;
use crate::servers::{self, Server};
use crate::store::{self, Store};

#[derive(Debug, thiserror::Error)]
pub enum PlacementError {
    #[error("placement: there is no node to run the service on; add one from Servers")]
    NoNode,
    #[error("placement: no such service")]
    NoService,
    #[error("placement")]
    Store(#[from] sqlx::Error),
}

/// The live nodes, and the nodes each service names.
#[derive(Clone, Debug)]
pub struct Fleet {
    /// Every live node, in id order.
    pub nodes: Vec<Server>,
    /// The nodes each service names, live or not, for the services that
    /// name any.
    named: HashMap<Uuid, HashSet<Uuid>>,
}

impl Fleet {
    /// Reads the live nodes and every service's named nodes.
    pub async fn load(conn: &mut PgConnection) -> Result<Self, sqlx::Error> {
        let nodes = servers::live_nodes(&mut *conn).await?;
        let mut named: HashMap<Uuid, HashSet<Uuid>> = HashMap::new();
        let rows =
            sqlx::query_as::<_, (Uuid, Uuid)>("SELECT service_id, server_id FROM service_nodes")
                .fetch_all(&mut *conn)
                .await?;
        for (service, server) in rows {
            named.entry(service).or_default().insert(server);
        }
        Ok(Self { nodes, named })
    }

    /// The live node with this id.
    pub fn node(&self, id: Uuid) -> Option<&Server> {
        self.nodes.iter().find(|n| n.id == id)
    }

    /// The nodes `service` runs on, in id order: the live nodes it names,
    /// or, `with_volume`, the first of them alone.
    pub fn targets(&self, service: Uuid, with_volume: bool) -> Vec<Uuid> {
        let Some(named) = self.named.get(&service) else {
            return Vec::new();
        };
        let live = self
            .nodes
            .iter()
            .filter(|n| named.contains(&n.id))
            .map(|n| n.id);
        if with_volume {
            live.take(1).collect()
        } else {
            live.collect()
        }
    }
}

/// A service as placement reads it, with its current deployment's volume.
#[derive(Clone, Debug, sqlx::FromRow)]
struct Placed {
    id: Uuid,
    /// Whether it has a deployment to run: one deploying or active.
    deployed: bool,
    /// Its current deployment's volume path; empty for none.
    volume: String,
}

impl Placed {
    fn targets(&self, fleet: &Fleet) -> Vec<Uuid> {
        if !self.deployed {
            return Vec::new();
        }
        fleet.targets(self.id, !self.volume.is_empty())
    }

    /// Whether it has a deployment to run and nowhere to run it, while
    /// there is a node to place it on.
    fn needs_pin(&self, fleet: &Fleet) -> bool {
        self.deployed && self.targets(fleet).is_empty() && !fleet.nodes.is_empty()
    }
}

/// Every service as placement reads it, or only `only`, in id order: its
/// current deployment is the one `deployments::current` picks, the newest
/// deploying one, else the newest active one.
async fn placed(conn: &mut PgConnection, only: Option<Uuid>) -> Result<Vec<Placed>, sqlx::Error> {
    sqlx::query_as::<_, Placed>(
        "SELECT s.id, d.id IS NOT NULL AS deployed,
             COALESCE(d.settings ->> 'volume_path', '') AS volume
           FROM services s LEFT JOIN LATERAL (
             SELECT x.id, x.settings FROM deployments x
             WHERE x.service_id = s.id AND x.status IN ('deploying', 'active')
             ORDER BY CASE x.status WHEN 'deploying' THEN 0 ELSE 1 END, x.id DESC LIMIT 1
           ) d ON true
           WHERE ($1::uuid IS NULL OR s.id = $1) ORDER BY s.id",
    )
    .bind(only)
    .fetch_all(conn)
    .await
}

/// Where services run: each service's target nodes, in id order, from one
/// reading of the fleet. A service with no deployment to run has none.
#[derive(Clone, Debug)]
pub struct Targets {
    pub fleet: Fleet,
    by_service: HashMap<Uuid, Vec<Uuid>>,
    /// The services whose current deployment has a volume.
    with_volume: HashSet<Uuid>,
}

impl Targets {
    /// Every service's targets.
    pub async fn load(conn: &mut PgConnection) -> Result<Self, sqlx::Error> {
        Self::read(conn, None).await
    }

    /// One service's targets; none for a service that isn't there.
    pub async fn of_service(conn: &mut PgConnection, service: Uuid) -> Result<Self, sqlx::Error> {
        Self::read(conn, Some(service)).await
    }

    async fn read(conn: &mut PgConnection, only: Option<Uuid>) -> Result<Self, sqlx::Error> {
        let fleet = Fleet::load(&mut *conn).await?;
        let placed = placed(&mut *conn, only).await?;
        let with_volume = placed
            .iter()
            .filter(|s| !s.volume.is_empty())
            .map(|s| s.id)
            .collect();
        let by_service = placed
            .into_iter()
            .map(|s| (s.id, s.targets(&fleet)))
            .collect();
        Ok(Self {
            fleet,
            by_service,
            with_volume,
        })
    }

    /// The nodes `service` runs on, in id order.
    pub fn of(&self, service: Uuid) -> &[Uuid] {
        self.by_service.get(&service).map_or(&[], Vec::as_slice)
    }

    /// Whether `service`'s current deployment has a volume, so it runs on
    /// one node alone.
    pub fn has_volume(&self, service: Uuid) -> bool {
        self.with_volume.contains(&service)
    }

    /// Whether `service` runs on `node`.
    pub fn runs(&self, service: Uuid, node: Uuid) -> bool {
        self.of(service).contains(&node)
    }

    /// The services that run on `node`, in id order.
    pub fn on(&self, node: Uuid) -> Vec<Uuid> {
        let mut out: Vec<Uuid> = self
            .by_service
            .iter()
            .filter(|(_, nodes)| nodes.contains(&node))
            .map(|(service, _)| *service)
            .collect();
        out.sort_unstable();
        out
    }

    /// Every (service, node) pair: each service on each of its targets.
    pub fn pairs(&self) -> impl Iterator<Item = (Uuid, Uuid)> + '_ {
        self.by_service
            .iter()
            .flat_map(|(service, nodes)| nodes.iter().map(move |node| (*service, *node)))
    }
}

/// Makes sure a service that is deploying has somewhere to run, and says
/// where: its targets. A service that names no live node is placed on one
/// (see [`pin`]); the global write lock is taken only then.
/// [`PlacementError::NoNode`] when there is no live node at all.
pub async fn place(store: &Store, service_id: Uuid) -> Result<Vec<Uuid>, PlacementError> {
    let mut conn = store.read().acquire().await?;
    if let Some(targets) = settled(&mut conn, service_id).await? {
        return Ok(targets);
    }
    drop(conn);
    let mut tx = store.write().await?;
    // Read again under the lock: another writer may have pinned it since.
    if let Some(targets) = settled(&mut tx, service_id).await? {
        return Ok(targets);
    }
    let fleet = Fleet::load(&mut tx).await?;
    let svc = placed(&mut tx, Some(service_id))
        .await?
        .pop()
        .ok_or(PlacementError::NoService)?;
    let node = pin(&mut tx, &fleet, &svc, store::now()).await?;
    tx.commit().await?;
    Ok(vec![node])
}

/// The service's targets when it needs no pin; `None` when it does.
async fn settled(
    conn: &mut PgConnection,
    service_id: Uuid,
) -> Result<Option<Vec<Uuid>>, PlacementError> {
    let fleet = Fleet::load(&mut *conn).await?;
    let svc = placed(&mut *conn, Some(service_id))
        .await?
        .pop()
        .ok_or(PlacementError::NoService)?;
    if fleet.nodes.is_empty() {
        return Err(PlacementError::NoNode);
    }
    Ok((!svc.needs_pin(&fleet)).then(|| svc.targets(&fleet)))
}

/// Places every deploying or running service that names no live node
/// (every node it named was deleted), and says how many moved. The global write lock is taken only when one needs it.
pub async fn repin(store: &Store, now: OffsetDateTime) -> Result<u64, PlacementError> {
    let mut conn = store.read().acquire().await?;
    let fleet = Fleet::load(&mut conn).await?;
    let any = placed(&mut conn, None)
        .await?
        .iter()
        .any(|s| s.needs_pin(&fleet));
    drop(conn);
    if !any {
        return Ok(0);
    }
    let mut tx = store.write().await?;
    let moved = repin_tx(&mut tx, now).await?;
    tx.commit().await?;
    Ok(moved)
}

/// [`repin`] in the caller's write transaction.
pub async fn repin_tx(conn: &mut PgConnection, now: OffsetDateTime) -> Result<u64, PlacementError> {
    let fleet = Fleet::load(&mut *conn).await?;
    let mut moved = 0;
    for svc in placed(&mut *conn, None).await? {
        if svc.needs_pin(&fleet) {
            pin(&mut *conn, &fleet, &svc, now).await?;
            moved += 1;
        }
    }
    Ok(moved)
}

/// Places `svc` on the live node with the most free memory at its last
/// snapshot, among those not gone stale when there are any (a node that
/// never said counts as none free; ties go to the lowest id): it names
/// that node alone from then on. The data of one with a volume stays on
/// the old node's: it starts empty on the new one.
async fn pin(
    conn: &mut PgConnection,
    fleet: &Fleet,
    svc: &Placed,
    now: OffsetDateTime,
) -> Result<Uuid, PlacementError> {
    // The first of the best: max_by_key keeps the last of equals, so walk
    // from the highest id down.
    let best = fleet
        .nodes
        .iter()
        .rev()
        .max_by_key(|n| (!ingest::stale(n, now), n.memory_free.unwrap_or(0)))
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
    sqlx::query("UPDATE services SET updated_at = $1 WHERE id = $2")
        .bind(now)
        .bind(svc.id)
        .execute(&mut *conn)
        .await?;
    Ok(best.id)
}
