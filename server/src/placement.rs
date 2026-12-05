//! Where services run: their target nodes. A service whose current
//! deployment runs on every node (the default) runs on every node its
//! project may use; one that runs on one node, because it has a volume or
//! asks to (`one_node`, for a worker or a bot that must not run twice),
//! runs on one of them, the node it is pinned to (`services.server_id`). A
//! project may use the live nodes `project_nodes` names for it, or every
//! live node when it names none.
//!
//! `services.server_id` is the node a service on one node is pinned to. It
//! is kept when the service goes back to every node, so the node its data
//! is on is remembered: a volume added back, or a rollback to a deployment
//! with one, runs there again while its project may still use it. A service
//! that never ran on one node has none.
//!
//! Desired state, settling deployments, the board and the API all read
//! targets from here; [`place`] and [`repin`] are the only writers of a pin.

use std::collections::{HashMap, HashSet};
use uuid::Uuid;

use sqlx::PgConnection;
use time::OffsetDateTime;

use crate::events::{self, Event, EventError, Subject, SubjectType};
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
    #[error("placement")]
    Event(#[from] EventError),
}

/// The live nodes, and the nodes each project that names some may use.
#[derive(Clone, Debug)]
pub struct Fleet {
    /// Every live node, in id order.
    pub nodes: Vec<Server>,
    /// The nodes each project names, for the projects that name any.
    named: HashMap<Uuid, HashSet<Uuid>>,
}

impl Fleet {
    /// Reads the live nodes and every project's named nodes.
    pub async fn load(conn: &mut PgConnection) -> Result<Self, sqlx::Error> {
        let nodes = servers::live_nodes(&mut *conn).await?;
        let mut named: HashMap<Uuid, HashSet<Uuid>> = HashMap::new();
        let rows =
            sqlx::query_as::<_, (Uuid, Uuid)>("SELECT project_id, server_id FROM project_nodes")
                .fetch_all(&mut *conn)
                .await?;
        for (project, server) in rows {
            named.entry(project).or_default().insert(server);
        }
        Ok(Self { nodes, named })
    }

    /// The live nodes `project` may use, in id order.
    pub fn allowed(&self, project: Uuid) -> impl Iterator<Item = &Server> {
        let named = self.named.get(&project);
        self.nodes
            .iter()
            .filter(move |n| named.is_none_or(|ids| ids.contains(&n.id)))
    }

    /// Whether `project` may use the live node `node`.
    pub fn is_allowed(&self, project: Uuid, node: Uuid) -> bool {
        self.allowed(project).any(|n| n.id == node)
    }

    /// The live node with this id.
    pub fn node(&self, id: Uuid) -> Option<&Server> {
        self.nodes.iter().find(|n| n.id == id)
    }

    /// The nodes a service of `project` runs on, in id order: every node
    /// the project may use, or, `on_one_node`, the node it is `pinned` to
    /// while the project may still use it (none otherwise, until
    /// [`place`] or [`repin`] pins it again).
    pub fn targets(&self, project: Uuid, pinned: Option<Uuid>, on_one_node: bool) -> Vec<Uuid> {
        if on_one_node {
            pinned
                .filter(|id| self.is_allowed(project, *id))
                .into_iter()
                .collect()
        } else {
            self.allowed(project).map(|n| n.id).collect()
        }
    }
}

/// A service as placement reads it, with its current deployment's volume
/// and where it asks to run.
#[derive(Clone, Debug, sqlx::FromRow)]
struct Placed {
    id: Uuid,
    project_id: Uuid,
    name: String,
    /// The node it is pinned to while it runs on one node, kept after: see
    /// the module's doc.
    server_id: Option<Uuid>,
    /// Whether it has a deployment to run: one deploying or active.
    deployed: bool,
    /// Its current deployment's volume path; empty for none.
    volume: String,
    /// Whether its current deployment asks to run on one node.
    one_node: bool,
}

impl Placed {
    /// Whether it runs on one node: it has a volume, or asks to.
    fn on_one_node(&self) -> bool {
        self.one_node || !self.volume.is_empty()
    }

    fn targets(&self, fleet: &Fleet) -> Vec<Uuid> {
        if !self.deployed {
            return Vec::new();
        }
        fleet.targets(self.project_id, self.server_id, self.on_one_node())
    }

    /// Whether it runs on one node and has nowhere it may run, while its
    /// project has a node to pin it to.
    fn needs_pin(&self, fleet: &Fleet) -> bool {
        self.deployed
            && self.on_one_node()
            && self.targets(fleet).is_empty()
            && fleet.allowed(self.project_id).next().is_some()
    }
}

/// Every service as placement reads it, or only `only`, in id order: its
/// current deployment is the one `deployments::current` picks, the newest
/// deploying one, else the newest active one.
async fn placed(conn: &mut PgConnection, only: Option<Uuid>) -> Result<Vec<Placed>, sqlx::Error> {
    sqlx::query_as::<_, Placed>(
        "SELECT s.id, s.project_id, s.name, s.server_id,
             d.id IS NOT NULL AS deployed, COALESCE(d.settings ->> 'volume_path', '') AS volume,
             COALESCE((d.settings ->> 'one_node')::boolean, false) AS one_node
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
    /// its pinned node alone.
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
/// where: its targets. A service whose current deployment runs on one node
/// and has no node its project may still use is pinned (see [`pin`]); the global
/// write lock is taken only then. [`PlacementError::NoNode`] when its
/// project may use no live node at all.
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
    if fleet.allowed(svc.project_id).next().is_none() {
        return Err(PlacementError::NoNode);
    }
    Ok((!svc.needs_pin(&fleet)).then(|| svc.targets(&fleet)))
}

/// Pins every service on one node that has nowhere it may run (its node
/// was deleted, or its project may no longer use it), and says how many
/// moved. The global write lock is taken only when one needs it.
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

/// Pins `svc` to the node its project may use with the most free memory
/// at its last snapshot, among those not gone stale when there are any (a
/// node that never said counts as none free; ties go to the lowest id),
/// and records the move when it was pinned elsewhere before. The data of
/// one with a volume stays on the old node's: it starts empty on the new
/// one.
async fn pin(
    conn: &mut PgConnection,
    fleet: &Fleet,
    svc: &Placed,
    now: OffsetDateTime,
) -> Result<Uuid, PlacementError> {
    // The first of the best: max_by_key keeps the last of equals, so walk
    // from the highest id down.
    let best = fleet
        .allowed(svc.project_id)
        .collect::<Vec<_>>()
        .into_iter()
        .rev()
        .max_by_key(|n| (!ingest::stale(n, now), n.memory_free.unwrap_or(0)))
        .ok_or(PlacementError::NoNode)?;
    sqlx::query("UPDATE services SET server_id = $1, updated_at = $2 WHERE id = $3")
        .bind(best.id)
        .bind(now)
        .bind(svc.id)
        .execute(&mut *conn)
        .await?;
    if let Some(old) = svc.server_id.filter(|old| *old != best.id) {
        // Why it left the old node: the node was removed (or is no
        // longer a node), or its project may no longer use it.
        let (was, why) = match servers::get(&mut *conn, old).await? {
            Some(s) if s.is_live_node() => (s.name, "which its project can no longer use"),
            Some(s) if s.deleted_at.is_none() => (s.name, "which is no longer a node"),
            Some(s) => (s.name, "which was removed"),
            None => (format!("server {old}"), "which was removed"),
        };
        events::record(
            &mut *conn,
            Event {
                action: "service.moved",
                actor: None,
                subject: Some(Subject {
                    kind: SubjectType::Service,
                    id: svc.id,
                }),
                details: events::summary(format!(
                    "Moved {} from {was}, {why}, to {}",
                    svc.name, best.name
                )),
                at: now,
            },
        )
        .await?;
    }
    Ok(best.id)
}
