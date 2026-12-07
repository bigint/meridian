//! [`place`], [`repin`] and [`set_nodes`] are the only writers of `service_nodes`.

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

#[derive(Clone, Debug)]
pub struct Fleet {
    pub nodes: Vec<Server>,
    named: HashMap<Uuid, HashSet<Uuid>>,
}

impl Fleet {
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

    pub fn node(&self, id: Uuid) -> Option<&Server> {
        self.nodes.iter().find(|n| n.id == id)
    }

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

    fn live_ids(&self) -> Vec<Uuid> {
        self.nodes.iter().map(|n| n.id).collect()
    }
}

#[derive(Clone, Debug, sqlx::FromRow)]
struct Placed {
    id: Uuid,
    current: Option<Uuid>,
    deployed: bool,
    volume: Option<String>,
    nodes: Option<Vec<Uuid>>,
    holding: bool,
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

    fn needs_pin(&self, fleet: &Fleet) -> bool {
        self.deployed && self.targets(fleet).is_empty() && !fleet.nodes.is_empty()
    }
}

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

#[derive(Clone, Debug)]
pub struct Targets {
    pub fleet: Fleet,
    by_service: HashMap<Uuid, Vec<Uuid>>,
    held: HashMap<Uuid, Vec<Uuid>>,
    with_volume: HashSet<Uuid>,
    moving: HashMap<Uuid, Move>,
}

#[derive(Clone, Debug)]
pub struct Move {
    pub deployment: Uuid,
    pub from: Uuid,
}

impl Targets {
    pub async fn load(conn: &mut PgConnection) -> Result<Self, sqlx::Error> {
        Self::read(conn, None).await
    }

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

    pub fn of(&self, service: Uuid) -> &[Uuid] {
        self.by_service.get(&service).map_or(&[], Vec::as_slice)
    }

    pub fn has_volume(&self, service: Uuid) -> bool {
        self.with_volume.contains(&service)
    }

    pub fn moving(&self, service: Uuid) -> Option<&Move> {
        self.moving.get(&service)
    }

    pub fn move_of(&self, deployment: Uuid) -> Option<(Uuid, &Move)> {
        self.moving
            .iter()
            .find(|(_, m)| m.deployment == deployment)
            .map(|(service, m)| (*service, m))
    }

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

    pub fn runs(&self, service: Uuid, node: Uuid) -> bool {
        self.of(service).contains(&node)
    }

    pub fn holds(&self, service: Uuid, node: Uuid) -> bool {
        self.held
            .get(&service)
            .is_some_and(|nodes| nodes.contains(&node))
    }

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

    pub fn pairs(&self) -> impl Iterator<Item = (Uuid, Uuid)> + '_ {
        self.by_service
            .iter()
            .flat_map(|(service, nodes)| nodes.iter().map(move |node| (*service, *node)))
    }
}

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
