use std::collections::{BTreeSet, HashMap};
use std::sync::Arc;

use sqlx::PgConnection;
use time::OffsetDateTime;
use uuid::Uuid;

use super::{Dropped, Reported, Service, World, connectors, targets};
use crate::cloudflare;
use crate::deployments::{self, Deployment};
use crate::desired;
use crate::live::Topic;
use crate::placement;
use crate::servers;
use crate::service;
use crate::store::{Store, Tx};

/// What a run of changes names, by topic.
#[derive(Debug, Default)]
pub(super) struct Changed {
    pub(super) servers: BTreeSet<Uuid>,
    pub(super) services: BTreeSet<Uuid>,
    /// Servers whose unit reports changed.
    pub(super) units: BTreeSet<Uuid>,
    pub(super) tunnel: bool,
}

impl Changed {
    /// What pages show of the changes, by the world before and after them.
    pub(super) fn topics(&self, worlds: [&World; 2]) -> BTreeSet<Topic> {
        let mut topics = BTreeSet::new();
        for world in worlds {
            for id in &self.services {
                topics.extend(Topic::service(world, *id));
            }
            for id in &self.servers {
                topics.extend(Topic::server(world, *id));
            }
        }
        // A unit tells of its own service only.
        let [before, after] = worlds;
        for id in &self.units {
            topics.insert(Topic::Server(*id));
            let (old, new) = (before.reported(*id), after.reported(*id));
            for unit in old.iter().chain(new) {
                let same = |other: &[Reported]| {
                    other.iter().any(|o| {
                        o.unit_key == unit.unit_key
                            && o.status == unit.status
                            && o.address == unit.address
                    })
                };
                if (!same(old) || !same(new))
                    && let Some(service) = desired::service_of(&unit.unit_key)
                {
                    topics.extend(Topic::service(after, service));
                    topics.extend(Topic::service(before, service));
                }
            }
        }
        if self.tunnel {
            topics.insert(Topic::Settings);
        }
        topics
    }

    pub(super) fn note(&mut self, topic: &str, key: Option<Uuid>) {
        match (topic, key) {
            ("server", Some(id)) => {
                self.servers.insert(id);
            }
            ("service", Some(id)) => {
                self.services.insert(id);
            }
            ("unit", Some(id)) => {
                self.units.insert(id);
            }
            ("tunnel", _) => self.tunnel = true,
            _ => {}
        }
    }
}

impl World {
    /// The cursor starts below the snapshot's xmin: every transaction under it is in the snapshot,
    /// and one at or above it that is too only has its changes taken again, which is harmless.
    pub(super) async fn load(store: &Store) -> Result<Self, sqlx::Error> {
        let mut tx = snapshot(store).await?;
        let xmin = sqlx::query_scalar::<_, i64>(
            "SELECT pg_snapshot_xmin(pg_current_snapshot())::text::bigint",
        )
        .fetch_one(&mut *tx)
        .await?;
        let ids = sqlx::query_scalar::<_, Uuid>("SELECT id FROM services")
            .fetch_all(&mut *tx)
            .await?;
        let services = services(&mut tx, &ids).await?;
        let servers: HashMap<Uuid, servers::Server> = servers::alive_in(&mut *tx, None)
            .await?
            .into_iter()
            .map(|s| (s.id, s))
            .collect();
        let reported = reported(&mut tx, None).await?;
        let dropped = dropped(&mut tx, None).await?;
        let tunnel = cloudflare::sealed_tunnel_token(&mut *tx).await?;
        tx.commit().await?;
        let targets = targets(&servers, &services);
        Ok(Self {
            version: xmin - 1,
            connectors: Arc::new(connectors(&targets)),
            targets: Arc::new(targets),
            servers: Arc::new(servers),
            services: Arc::new(services),
            reported: Arc::new(reported),
            dropped: Arc::new(dropped),
            tunnel,
        })
    }

    /// Reads the keys named as they are now, so taking a change twice or late is harmless.
    pub(super) async fn apply(
        &self,
        store: &Store,
        changed: &Changed,
        version: i64,
    ) -> Result<Self, sqlx::Error> {
        let mut tx = snapshot(store).await?;
        let mut next = self.clone();
        next.version = version;
        if !changed.services.is_empty() {
            let ids: Vec<Uuid> = changed.services.iter().copied().collect();
            let mut kept = (*self.services).clone();
            kept.retain(|id, _| !changed.services.contains(id));
            kept.extend(services(&mut tx, &ids).await?);
            next.services = Arc::new(kept);
            let mut gone = (*self.dropped).clone();
            gone.retain(|_, d| !changed.services.contains(&d.service));
            gone.extend(dropped(&mut tx, Some(&ids)).await?);
            next.dropped = Arc::new(gone);
        }
        if !changed.servers.is_empty() {
            let ids: Vec<Uuid> = changed.servers.iter().copied().collect();
            let mut kept = (*self.servers).clone();
            kept.retain(|id, _| !changed.servers.contains(id));
            kept.extend(
                servers::alive_in(&mut *tx, Some(&ids))
                    .await?
                    .into_iter()
                    .map(|s| (s.id, s)),
            );
            next.servers = Arc::new(kept);
        }
        if !changed.servers.is_empty() || !changed.services.is_empty() {
            let targets = targets(&next.servers, &next.services);
            next.connectors = Arc::new(connectors(&targets));
            next.targets = Arc::new(targets);
        }
        if !changed.units.is_empty() {
            let ids: Vec<Uuid> = changed.units.iter().copied().collect();
            let mut units = (*self.reported).clone();
            units.retain(|id, _| !changed.units.contains(id));
            units.extend(reported(&mut tx, Some(&ids)).await?);
            next.reported = Arc::new(units);
        }
        if changed.tunnel {
            next.tunnel = cloudflare::sealed_tunnel_token(&mut *tx).await?;
        }
        tx.commit().await?;
        Ok(next)
    }
}

/// One snapshot for every read, so what is loaded together fits together.
async fn snapshot(store: &Store) -> Result<Tx, sqlx::Error> {
    store
        .read()
        .begin_with("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY")
        .await
}

/// Only the services still here; one gone is left out.
async fn services(
    conn: &mut PgConnection,
    ids: &[Uuid],
) -> Result<HashMap<Uuid, Arc<Service>>, sqlx::Error> {
    let placed = placement::placed(&mut *conn, Some(ids)).await?;
    let mut named: HashMap<Uuid, service::Named> = service::with_ids(&mut *conn, ids)
        .await?
        .into_iter()
        .map(|svc| (svc.id, svc))
        .collect();
    let current: Vec<Uuid> = placed.iter().filter_map(|p| p.current).collect();
    let mut runs: HashMap<Uuid, Deployment> = deployments::with_ids(&mut *conn, &current)
        .await?
        .into_iter()
        .map(|d| (d.id, d))
        .collect();
    let mut domains = service::domains_of(&mut *conn, ids).await?;
    let mut credentials = service::sealed_credentials(&mut *conn, ids).await?;
    let mut pins: HashMap<Uuid, Vec<Uuid>> = HashMap::new();
    for (service, node) in placement::pins(&mut *conn, Some(ids)).await? {
        pins.entry(service).or_default().push(node);
    }
    Ok(placed
        .into_iter()
        .filter_map(|placed| {
            let id = placed.id;
            let svc = Service {
                named: named.remove(&id)?,
                current: placed.current.and_then(|d| runs.remove(&d)),
                domains: domains.remove(&id).unwrap_or_default(),
                credentials: credentials.remove(&id),
                pins: pins.remove(&id).unwrap_or_default(),
                placed,
            };
            Some((id, Arc::new(svc)))
        })
        .collect())
}

async fn reported(
    conn: &mut PgConnection,
    servers: Option<&[Uuid]>,
) -> Result<HashMap<Uuid, Arc<Vec<Reported>>>, sqlx::Error> {
    let rows = sqlx::query_as::<_, Reported>(
        "SELECT server_id, unit_key, status, address FROM unit_reports
           WHERE ($1::uuid[] IS NULL OR server_id = ANY($1))
           ORDER BY server_id, unit_key",
    )
    .bind(servers)
    .fetch_all(conn)
    .await?;
    let mut out: HashMap<Uuid, Vec<Reported>> = HashMap::new();
    for row in rows {
        out.entry(row.server_id).or_default().push(row);
    }
    Ok(out
        .into_iter()
        .map(|(server, units)| (server, Arc::new(units)))
        .collect())
}

async fn dropped(
    conn: &mut PgConnection,
    services: Option<&[Uuid]>,
) -> Result<HashMap<Uuid, Dropped>, sqlx::Error> {
    Ok(sqlx::query_as::<_, (Uuid, Uuid, OffsetDateTime)>(
        "SELECT volume_id, service_id, dropped_at FROM dropped_volumes
           WHERE ($1::uuid[] IS NULL OR service_id = ANY($1))",
    )
    .bind(services)
    .fetch_all(conn)
    .await?
    .into_iter()
    .map(|(volume, service, at)| (volume, Dropped { service, at }))
    .collect())
}
