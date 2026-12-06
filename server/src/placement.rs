//! Where services run: their target nodes. A service is set to run on the
//! nodes `service_nodes` names for it: one by default, which [`place`]
//! picks on its first deploy, or more, staged in its settings, to run it in
//! several places. Each deployment runs on its own nodes
//! (`deployments.nodes`), the live ones, or the service's when none of
//! those is live: the staged ones for the deployment that applies them,
//! else the service's as they were when it started deploying. So a
//! deployment that moves a service rolls out to its new nodes while the
//! active one keeps serving on the old ones (it is *held* there); its nodes
//! become the service's once it goes live, and one that fails leaves the
//! service where it ran. A deployment with a volume runs on one node, the
//! first: its data lives there, and one that moves it takes its data along
//! (see [`Move`]).
//!
//! A service that is deploying and names no live node (it never ran, or
//! every node it named was deleted) is placed on one (see [`pin`]).
//!
//! Desired state, settling deployments, the board and the API all read
//! targets from here; [`place`], [`repin`] and [`set_nodes`], when a
//! deployment goes live on its own nodes, are the only writers of
//! `service_nodes`.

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

    /// The nodes a deployment of `service` runs on, in id order: the live
    /// ones of `nodes`, its own, or when none of those is live, the live
    /// nodes the service names; `with_volume`, the first of them alone.
    pub fn targets(&self, service: Uuid, nodes: Option<&[Uuid]>, with_volume: bool) -> Vec<Uuid> {
        let live = |named: &dyn Fn(Uuid) -> bool| -> Vec<Uuid> {
            self.nodes
                .iter()
                .map(|n| n.id)
                .filter(|id| named(*id))
                .collect()
        };
        let mut out = nodes.map_or_else(Vec::new, |nodes| live(&|id| nodes.contains(&id)));
        if out.is_empty()
            && let Some(named) = self.named.get(&service)
        {
            out = live(&|id| named.contains(&id));
        }
        if with_volume {
            out.truncate(1);
        }
        out
    }

    /// The ids of the live nodes.
    fn live_ids(&self) -> Vec<Uuid> {
        self.nodes.iter().map(|n| n.id).collect()
    }
}

/// A service as placement reads it, with its current deployment's volume
/// and nodes, and, while that one deploys, its active one's.
#[derive(Clone, Debug, sqlx::FromRow)]
struct Placed {
    id: Uuid,
    /// Its current deployment.
    current: Option<Uuid>,
    /// Whether it has a deployment to run: one deploying or active.
    deployed: bool,
    /// Its current deployment's volume path, when it has one.
    volume: Option<String>,
    /// Its current deployment's nodes.
    nodes: Option<Vec<Uuid>>,
    /// Whether its current deployment is deploying with an active one
    /// still serving.
    holding: bool,
    /// That active deployment's volume path and nodes.
    held_volume: Option<String>,
    held_nodes: Option<Vec<Uuid>>,
}

impl Placed {
    fn targets(&self, fleet: &Fleet) -> Vec<Uuid> {
        if !self.deployed {
            return Vec::new();
        }
        fleet.targets(self.id, self.nodes.as_deref(), self.volume.is_some())
    }

    /// The nodes its active deployment keeps serving on while the current
    /// one deploys elsewhere: the active one's targets that the current
    /// one's aren't, in id order.
    fn held(&self, fleet: &Fleet, targets: &[Uuid]) -> Vec<Uuid> {
        if !self.holding {
            return Vec::new();
        }
        let mut held = fleet.targets(
            self.id,
            self.held_nodes.as_deref(),
            self.held_volume.is_some(),
        );
        held.retain(|id| !targets.contains(id));
        held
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
        "SELECT s.id, d.id AS current, d.id IS NOT NULL AS deployed,
             d.settings ->> 'volume_path' AS volume, d.nodes,
             a.id IS NOT NULL AS holding,
             a.settings ->> 'volume_path' AS held_volume, a.nodes AS held_nodes
           FROM services s LEFT JOIN LATERAL (
             SELECT x.id, x.status, x.settings, x.nodes FROM deployments x
             WHERE x.service_id = s.id AND x.status IN ('deploying', 'active')
             ORDER BY CASE x.status WHEN 'deploying' THEN 0 ELSE 1 END, x.id DESC LIMIT 1
           ) d ON true LEFT JOIN LATERAL (
             SELECT x.id, x.settings, x.nodes FROM deployments x
             WHERE x.service_id = s.id AND x.status = 'active' AND d.status = 'deploying'
             ORDER BY x.id DESC LIMIT 1
           ) a ON true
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
    /// The nodes each service's active deployment is held on while a newer
    /// one deploys elsewhere, for the services that have any.
    held: HashMap<Uuid, Vec<Uuid>>,
    /// The services whose current deployment has a volume.
    with_volume: HashSet<Uuid>,
    /// The services with a volume whose current deployment moves them to
    /// another node, with their data.
    moving: HashMap<Uuid, Move>,
}

/// A service with a volume on its way to another node: the deployment that
/// moves it deploys on the new node, while the active one is held on the
/// old one. The old node stops it and sends its volume's data; the new one
/// makes its volume from that data before it first runs it.
#[derive(Clone, Debug)]
pub struct Move {
    /// The deployment that moves it.
    pub deployment: Uuid,
    /// The node it moves off.
    pub from: Uuid,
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
            .filter(|s| s.volume.is_some())
            .map(|s| s.id)
            .collect();
        let mut by_service = HashMap::new();
        let mut held = HashMap::new();
        let mut moving = HashMap::new();
        for s in placed {
            let targets = s.targets(&fleet);
            let on = s.held(&fleet, &targets);
            if let (Some(deployment), Some(&from), Some(_), Some(_)) =
                (s.current, on.first(), &s.volume, &s.held_volume)
            {
                moving.insert(s.id, Move { deployment, from });
            }
            if !on.is_empty() {
                held.insert(s.id, on);
            }
            by_service.insert(s.id, targets);
        }
        Ok(Self {
            fleet,
            by_service,
            held,
            with_volume,
            moving,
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

    /// How `service` moves to another node with its volume, while it does.
    pub fn moving(&self, service: Uuid) -> Option<&Move> {
        self.moving.get(&service)
    }

    /// The move deployment `deployment` makes, with its service.
    pub fn move_of(&self, deployment: Uuid) -> Option<(Uuid, &Move)> {
        self.moving
            .iter()
            .find(|(_, m)| m.deployment == deployment)
            .map(|(service, m)| (*service, m))
    }

    /// The services moving off `node` with their volumes, in id order.
    pub fn moving_from(&self, node: Uuid) -> Vec<(Uuid, &Move)> {
        let mut out: Vec<(Uuid, &Move)> = self
            .moving
            .iter()
            .filter(|(_, m)| m.from == node)
            .map(|(service, m)| (*service, m))
            .collect();
        out.sort_unstable_by_key(|(service, _)| *service);
        out
    }

    /// Whether `service` runs on `node`.
    pub fn runs(&self, service: Uuid, node: Uuid) -> bool {
        self.of(service).contains(&node)
    }

    /// Whether `service`'s active deployment is held on `node`: the node
    /// keeps running it, as it is, while a newer one deploys elsewhere.
    pub fn holds(&self, service: Uuid, node: Uuid) -> bool {
        self.held
            .get(&service)
            .is_some_and(|nodes| nodes.contains(&node))
    }

    /// The services held on `node`, in id order.
    pub fn held_on(&self, node: Uuid) -> Vec<Uuid> {
        let mut out: Vec<Uuid> = self
            .held
            .iter()
            .filter(|(_, nodes)| nodes.contains(&node))
            .map(|(service, _)| *service)
            .collect();
        out.sort_unstable();
        out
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
    // Its deployments that run on no live node run there too.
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

/// Sets `service` to run on `nodes`, the ones not deleted, as a deployment
/// that went live with them does: a later deployment that moves nothing
/// runs on them. Nothing changes when none is left.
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

/// The nodes `service` is set to run on, by server id, in id order.
async fn named(conn: &mut PgConnection, service: Uuid) -> Result<Vec<Uuid>, sqlx::Error> {
    sqlx::query_scalar::<_, Uuid>(
        "SELECT server_id FROM service_nodes WHERE service_id = $1 ORDER BY server_id",
    )
    .bind(service)
    .fetch_all(conn)
    .await
}
