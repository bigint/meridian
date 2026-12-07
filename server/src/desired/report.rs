use std::collections::{BTreeSet, HashMap, HashSet};
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use std::time::Duration;
use uuid::Uuid;

use meridian_proto::node::{
    Connector, MAX_CONNECTORS, MAX_ERROR_BYTES, PROXY_PEER_PORT, Report, UNIT_TIMEOUT, UnitReport,
    UnitStatus, tailnet_name,
};
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::{DesiredError, Started, contains, heard_since, key, node_heard, node_seen, service_of};
use crate::cloudflare;
use crate::deployments::{self, Status, truncate};
use crate::join::subnet;
use crate::placement::{self, Fleet, Targets};
use crate::servers::Server;
use crate::service;
use crate::store::{Store, Tx};

pub const SWEEP_EVERY: Duration = Duration::from_secs(15);
/// Counted from when the image was ready or this process started, whichever is later.
const DEPLOY_TIMEOUT: Duration = Duration::from_mins(30);
const TIMED_OUT: &str = "Not every node finished it in 30 minutes.";

#[derive(sqlx::FromRow)]
struct Reported {
    server_id: Uuid,
    #[sqlx(try_from = "String")]
    status: UnitStatus,
    error: Option<String>,
}

/// Only units of services that target the node are kept as reported: a serving unit routes traffic there.
pub async fn record(
    store: &Store,
    server: &Server,
    report: &Report,
    now: OffsetDateTime,
    started: Started,
) -> Result<bool, DesiredError> {
    let server_id = server.id;
    let proxy = proxy_address(server, report.proxy.as_deref());
    let mut moved = false;
    let mut tx = store.write().await?;
    node_seen(&mut tx, server, now).await?;
    let targets = Targets::load(&mut tx).await?;
    let units = Units::load(&mut tx, server_id, &targets).await?;
    moved |= note_server(&mut tx, server, report, proxy).await?;
    if server.deleted_at.is_none()
        && let Some(reported) = &report.connectors
    {
        let connectors = connectors(reported);
        cloudflare::rows::put_connectors(&mut tx, server_id, &connectors, now).await?;
    }
    let mut settling = BTreeSet::new();
    for unit in &report.units {
        let Some((status, placed)) = units.status(&mut tx, unit).await? else {
            continue;
        };
        let (error, address) = if placed {
            (
                unit.error
                    .as_deref()
                    .map(|error| truncate(error, MAX_ERROR_BYTES)),
                unit_address(server, unit.address.as_deref()),
            )
        } else {
            (Some(NOT_PLACED), None)
        };
        sqlx::query(
            "INSERT INTO unit_reports
               (server_id, unit_key, deployment_id, status, error, address, reported_at)
             VALUES ($1, $2, $3, $4, $5, $6, $7)
             ON CONFLICT (server_id, unit_key) DO UPDATE SET deployment_id = excluded.deployment_id,
               status = excluded.status, error = excluded.error, address = excluded.address,
               reported_at = excluded.reported_at",
        )
        .bind(server_id)
        .bind(&unit.key)
        .bind(unit.deployment)
        .bind(status.as_str())
        .bind(error)
        .bind(address)
        .bind(now)
        .execute(&mut *tx)
        .await?;
        if placed && matches!(status, UnitStatus::Succeeded | UnitStatus::Failed) {
            settling.insert(unit.deployment);
        }
    }
    for id in settling {
        moved |= settle(&mut tx, &targets.fleet, id, now, started, false).await?;
    }
    tx.commit().await?;
    Ok(moved)
}

/// Waits count from process start: nodes that finished while Meridian was down say so when they reach it again.
pub async fn sweep(
    store: &Store,
    now: OffsetDateTime,
    started: Started,
) -> Result<bool, DesiredError> {
    let repinned = placement::repin(store, now).await? > 0;
    super::volumes::sweep(store).await;
    // A build's image is ready at about its builder's last word; others' when made.
    let deploying = sqlx::query_as::<_, (Uuid, bool)>(
        "SELECT id, GREATEST(COALESCE(heard_at, started_at, created_at), $1) < $2
         FROM deployments WHERE status = 'deploying' ORDER BY id",
    )
    .bind(started.at)
    .bind(now - DEPLOY_TIMEOUT)
    .fetch_all(store.read())
    .await?;
    if deploying.is_empty() {
        return Ok(repinned);
    }
    let mut tx = store.write().await?;
    let fleet = Fleet::load(&mut tx).await?;
    let mut moved = repinned;
    for (id, overdue) in deploying {
        moved |= settle(&mut tx, &fleet, id, now, started, overdue).await?;
    }
    tx.commit().await?;
    Ok(moved)
}

async fn settle(
    conn: &mut PgConnection,
    fleet: &Fleet,
    id: Uuid,
    now: OffsetDateTime,
    started: Started,
    overdue: bool,
) -> Result<bool, sqlx::Error> {
    let Some(d) = deployments::get(&mut *conn, id).await? else {
        return Ok(false);
    };
    if d.status != Status::Deploying {
        return Ok(false);
    }
    let Some(svc) = service::get(&mut *conn, d.service_id).await? else {
        return Ok(false);
    };
    let targets = fleet.targets(svc.id, d.nodes.as_deref(), d.settings.has_volume());
    let reports = sqlx::query_as::<_, Reported>(
        "SELECT server_id, status, error FROM unit_reports
         WHERE unit_key = $1 AND deployment_id = $2 AND error IS DISTINCT FROM $3
         ORDER BY server_id",
    )
    .bind(key(svc.id))
    .bind(d.id)
    .bind(NOT_PLACED)
    .fetch_all(&mut *conn)
    .await?;
    let failed = reports
        .iter()
        .find(|r| r.status == UnitStatus::Failed && targets.contains(&r.server_id));
    if let Some(failed) = failed {
        let node = fleet
            .node(failed.server_id)
            .map_or("a node", |n| n.name.as_str());
        let why = failed.error.as_deref().unwrap_or("its unit didn't deploy");
        let error = format!("On {node}: {why}");
        deployments::set_status(&mut *conn, d.id, Status::Failed, Some(&error), now).await?;
        return Ok(true);
    }
    let succeeded: HashSet<Uuid> = reports
        .iter()
        .filter(|r| r.status == UnitStatus::Succeeded)
        .map(|r| r.server_id)
        .collect();
    // Nodes apply units one at a time, so a busy one gets here later; a start older than UNIT_TIMEOUT means it died.
    let busy: HashSet<Uuid> = sqlx::query_scalar::<_, Uuid>(
        "SELECT DISTINCT server_id FROM unit_reports
         WHERE status = 'applying' AND server_id = ANY($1)
           AND CASE WHEN reported_at >= $4 THEN GREATEST(reported_at, $2) ELSE reported_at END > $3",
    )
    .bind(&targets[..])
    .bind(started.at)
    .bind(now - UNIT_TIMEOUT)
    .bind(started.alive_from(UNIT_TIMEOUT))
    .fetch_all(&mut *conn)
    .await?
    .into_iter()
    .collect();
    let counted: Vec<Uuid> = targets
        .into_iter()
        .filter(|id| {
            fleet
                .node(*id)
                .is_some_and(|n| node_counts(n, busy.contains(id), now, started))
        })
        .collect();
    if counted.is_empty() || !counted.iter().all(|id| succeeded.contains(id)) {
        let working = counted
            .iter()
            .any(|id| busy.contains(id) && !succeeded.contains(id));
        if !overdue || working {
            return Ok(false);
        }
        deployments::set_status(&mut *conn, d.id, Status::Failed, Some(TIMED_OUT), now).await?;
        return Ok(true);
    }
    // A newer active deployment wins: one service, one active.
    let newer = sqlx::query_scalar::<_, i64>(
        "SELECT COUNT(*) FROM deployments WHERE service_id = $1 AND id > $2 AND status = 'active'",
    )
    .bind(svc.id)
    .bind(d.id)
    .fetch_one(&mut *conn)
    .await?;
    if newer > 0 {
        deployments::set_status(&mut *conn, d.id, Status::Cancelled, None, now).await?;
        return Ok(true);
    }
    go_live(conn, &d, now).await?;
    Ok(true)
}

async fn go_live(
    conn: &mut PgConnection,
    d: &deployments::Deployment,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    sqlx::query(
        "UPDATE deployments SET status = 'active', finished_at = $1 WHERE id = $2 AND status = 'deploying'",
    )
    .bind(now)
    .bind(d.id)
    .execute(&mut *conn)
    .await?;
    sqlx::query(
        "UPDATE deployments
         SET status = CASE status WHEN 'active' THEN 'removed' ELSE 'cancelled' END,
           finished_at = $1
         WHERE service_id = $2 AND status IN ('active', 'deploying') AND id < $3",
    )
    .bind(now)
    .bind(d.service_id)
    .bind(d.id)
    .execute(&mut *conn)
    .await?;
    // Its nodes become the service's, so a later deployment that moves nothing runs there too.
    if let Some(nodes) = &d.nodes {
        placement::set_nodes(&mut *conn, d.service_id, nodes, now).await?;
    }
    Ok(())
}

/// `servers.last_seen_at` doesn't count: the snapshot agent sets it even while meridian-node is down.
fn node_counts(node: &Server, busy: bool, now: OffsetDateTime, started: Started) -> bool {
    // An 'applying' row outliving its node's silence was left by a node that died.
    let working = busy
        && heard_since(node.node_seen_at, started, UNIT_TIMEOUT)
            .is_some_and(|seen| now - seen < UNIT_TIMEOUT);
    working || node_heard(node.node_seen_at, now, started)
}

pub const NOT_PLACED: &str = "Meridian doesn't place this unit on this server";

/// Container labels don't count: anything on the node can set them.
pub async fn ran_on(
    conn: &mut PgConnection,
    server: Uuid,
    service: Uuid,
) -> Result<bool, sqlx::Error> {
    let reported = sqlx::query_scalar::<_, bool>(
        "SELECT EXISTS (SELECT 1 FROM unit_reports
                        WHERE server_id = $1 AND unit_key = $2
                          AND error IS DISTINCT FROM $3)",
    )
    .bind(server)
    .bind(key(service))
    .bind(NOT_PLACED)
    .fetch_one(&mut *conn)
    .await?;
    if reported {
        return Ok(true);
    }
    Ok(Targets::of_service(conn, service)
        .await?
        .runs(service, server))
}

struct Units {
    placed: HashSet<Uuid>,
    reported: HashMap<String, (String, bool)>,
}

impl Units {
    async fn load(
        conn: &mut PgConnection,
        server_id: Uuid,
        targets: &Targets,
    ) -> Result<Self, sqlx::Error> {
        // A node holding the active deployment while a newer one deploys elsewhere still runs it.
        let placed = targets
            .on(server_id)
            .into_iter()
            .chain(targets.held_on(server_id))
            .collect();
        let reported = sqlx::query_as::<_, (String, String, bool)>(
            "SELECT unit_key, status, error IS DISTINCT FROM $2
               FROM unit_reports WHERE server_id = $1",
        )
        .bind(server_id)
        .bind(NOT_PLACED)
        .fetch_all(&mut *conn)
        .await?
        .into_iter()
        .map(|(key, status, placed)| (key, (status, placed)))
        .collect();
        Ok(Self { placed, reported })
    }

    /// Any other unit is kept as failed and not placed, so the node removes it and no route leads to it.
    async fn status(
        &self,
        conn: &mut PgConnection,
        unit: &UnitReport,
    ) -> Result<Option<(UnitStatus, bool)>, sqlx::Error> {
        let Some(service) = service_of(&unit.key).filter(|id| unit.key == key(*id)) else {
            return Ok(None);
        };
        if self.placed.contains(&service) {
            let of_service = sqlx::query_scalar::<_, bool>(
                "SELECT EXISTS (SELECT 1 FROM deployments WHERE id = $1 AND service_id = $2)",
            )
            .bind(unit.deployment)
            .bind(service)
            .fetch_one(conn)
            .await?;
            return Ok(of_service.then_some((unit.status, true)));
        }
        let removing = self
            .reported
            .get(&unit.key)
            .filter(|(status, _)| status != UnitStatus::Removed.as_str());
        Ok(match (unit.status, removing) {
            (UnitStatus::Removed | UnitStatus::Failed, Some(&(_, placed))) => {
                Some((unit.status, placed))
            }
            (UnitStatus::Removed, None) | (_, Some(_)) => None,
            (_, None) => Some((UnitStatus::Failed, false)),
        })
    }
}

async fn note_server(
    tx: &mut Tx,
    server: &Server,
    report: &Report,
    proxy: Option<String>,
) -> Result<bool, sqlx::Error> {
    let mut moved = false;
    if let Some(proxy) = proxy {
        moved |= set(tx, server.id, PROXY_ADDRESS, proxy).await?;
    }
    if let Some(name) = report.tailnet_name.as_deref().and_then(tailnet_name) {
        moved |= set(tx, server.id, TAILNET_NAME, name).await?;
    }
    if let Some(ip) = report.tailnet_ip.as_deref().and_then(tailnet_ip) {
        moved |= set(tx, server.id, TAILNET_IP, ip).await?;
    }
    Ok(moved)
}

const PROXY_ADDRESS: &str =
    "UPDATE servers SET proxy_address = $1 WHERE id = $2 AND proxy_address IS DISTINCT FROM $1";
const TAILNET_NAME: &str =
    "UPDATE servers SET tailnet_name = $1 WHERE id = $2 AND tailnet_name IS DISTINCT FROM $1";
const TAILNET_IP: &str =
    "UPDATE servers SET tailnet_ip = $1 WHERE id = $2 AND tailnet_ip IS DISTINCT FROM $1";

async fn set<T>(tx: &mut Tx, id: Uuid, update: &'static str, value: T) -> Result<bool, sqlx::Error>
where
    T: for<'q> sqlx::Encode<'q, sqlx::Postgres> + sqlx::Type<sqlx::Postgres> + Send,
{
    let changed = sqlx::query(update)
        .bind(value)
        .bind(id)
        .execute(&mut **tx)
        .await?
        .rows_affected();
    Ok(changed > 0)
}

fn proxy_address(server: &Server, reported: Option<&str>) -> Option<String> {
    if server.deleted_at.is_some() {
        return None;
    }
    let addr = reported?.parse::<SocketAddr>().ok()?;
    let on_subnet = server
        .node_index
        .is_some_and(|node| contains(&subnet(node), addr.ip()));
    (on_subnet && addr.port() == PROXY_PEER_PORT).then(|| addr.to_string())
}

fn tailnet_ip(reported: &str) -> Option<String> {
    let ip = reported.trim().parse::<Ipv4Addr>().ok()?;
    let [a, b, ..] = ip.octets();
    (a == 100 && (64..128).contains(&b)).then(|| ip.to_string())
}

fn connectors(reported: &[Connector]) -> Vec<Connector> {
    let uuid = |id: &str| {
        id.len() == 36
            && id.char_indices().all(|(at, c)| match at {
                8 | 13 | 18 | 23 => c == '-',
                _ => c.is_ascii_hexdigit(),
            })
    };
    let sha256 = |hash: &str| {
        hash.len() == 64
            && hash
                .bytes()
                .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
    };
    let mut seen = HashSet::new();
    reported
        .iter()
        .filter(|c| uuid(&c.id) && sha256(&c.token_hash))
        .filter(|c| seen.insert(c.id.to_ascii_lowercase()))
        .take(MAX_CONNECTORS)
        .map(|c| Connector {
            id: c.id.to_ascii_lowercase(),
            token_hash: c.token_hash.clone(),
        })
        .collect()
}

fn unit_address(server: &Server, reported: Option<&str>) -> Option<String> {
    if server.deleted_at.is_some() {
        return None;
    }
    let ip = reported?.parse::<IpAddr>().ok()?;
    let on_subnet = server
        .node_index
        .is_some_and(|node| contains(&subnet(node), ip));
    on_subnet.then(|| ip.to_string())
}
