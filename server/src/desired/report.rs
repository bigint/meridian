//! What a node reported about its units, kept, and the deployments it
//! settles.

use std::collections::{HashMap, HashSet};
use std::net::{IpAddr, Ipv4Addr, SocketAddr};

use meridian_proto::node::{
    MAX_ERROR_BYTES, MAX_KEY_BYTES, PROXY_MESH_PORT, Report, UnitReport, UnitStatus,
};
use sqlx::{PgConnection, PgExecutor};
use time::OffsetDateTime;

use super::{DesiredError, key, service_of};
use crate::deployments::{self, Status, truncate};
use crate::join::subnet;
use crate::servers::Server;
use crate::service;
use crate::store::Store;

/// Keeps what `server` reported about its units, and moves their
/// deployments on: succeeded makes a deploying deployment active and removes
/// the service's earlier ones, or is itself removed under a newer active
/// one; failed fails it, and the previous active deployment keeps serving.
/// It also keeps where the node's proxy is, when that is on the node's own
/// container subnet. It says whether anything moved.
///
/// A node's word is kept as it is only for units Meridian placed on it (see
/// `Units::status`), since a unit that succeeded routes its service's
/// traffic to the node.
pub async fn record(
    store: &Store,
    server: &Server,
    report: &Report,
    now: OffsetDateTime,
) -> Result<bool, DesiredError> {
    let server_id = server.id;
    let proxy = proxy_address(server, &report.proxy);
    let mut moved = false;
    let mut tx = store.write().await?;
    let units = Units::load(&mut tx, server_id).await?;
    if let Some(proxy) = proxy {
        let changed = sqlx::query(
            "UPDATE servers SET proxy_address = $1
             WHERE id = $2 AND proxy_address IS DISTINCT FROM $3",
        )
        .bind(&proxy)
        .bind(server_id)
        .bind(&proxy)
        .execute(&mut *tx)
        .await?
        .rows_affected();
        moved |= changed > 0;
    }
    for unit in &report.units {
        if unit.key.is_empty() || unit.key.len() > MAX_KEY_BYTES {
            continue;
        }
        let Some((status, placed)) = units.status(&mut tx, unit).await? else {
            continue;
        };
        let error = if placed {
            (!unit.error.is_empty()).then(|| truncate(&unit.error, MAX_ERROR_BYTES))
        } else {
            Some(NOT_PLACED)
        };
        sqlx::query(
            "INSERT INTO unit_reports (server_id, unit_key, deployment_id, fingerprint, status, error)
             VALUES ($1, $2, $3, $4, $5, $6)
             ON CONFLICT (server_id, unit_key) DO UPDATE SET deployment_id = excluded.deployment_id,
               fingerprint = excluded.fingerprint, status = excluded.status, error = excluded.error",
        )
        .bind(server_id)
        .bind(&unit.key)
        .bind(unit.deployment)
        .bind(&unit.fingerprint)
        .bind(status.as_str())
        .bind(error)
        .execute(&mut *tx)
        .await?;
        if matches!(status, UnitStatus::Succeeded | UnitStatus::Failed) {
            moved |= settle(
                &mut tx,
                server_id,
                &unit.key,
                unit.deployment,
                status,
                error,
                now,
            )
            .await?;
        }
    }
    tx.commit().await?;
    Ok(moved)
}

/// Moves a deploying deployment on from its node's word. Only the node the
/// service is placed on settles it, and only for the service's own unit.
async fn settle(
    conn: &mut PgConnection,
    server_id: i64,
    unit_key: &str,
    deployment_id: i64,
    status: UnitStatus,
    error: Option<&str>,
    now: OffsetDateTime,
) -> Result<bool, sqlx::Error> {
    let Some(d) = deployments::get(&mut *conn, deployment_id).await? else {
        return Ok(false);
    };
    let Some(svc) = service::get(&mut *conn, d.service_id).await? else {
        return Ok(false);
    };
    if d.status != Status::Deploying || svc.server_id != Some(server_id) || unit_key != key(svc.id)
    {
        return Ok(false);
    }
    if status == UnitStatus::Failed {
        deployments::set_status(&mut *conn, d.id, Status::Failed, error, now).await?;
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
        deployments::set_status(&mut *conn, d.id, Status::Removed, None, now).await?;
        return Ok(true);
    }
    sqlx::query(
        "UPDATE deployments SET status = 'active', finished_at = $1 WHERE id = $2 AND status = 'deploying'",
    )
    .bind(now)
    .bind(d.id)
    .execute(&mut *conn)
    .await?;
    sqlx::query(
        "UPDATE deployments SET status = 'removed', finished_at = $1
         WHERE service_id = $2 AND status IN ('active', 'deploying') AND id < $3",
    )
    .bind(now)
    .bind(svc.id)
    .bind(d.id)
    .execute(&mut *conn)
    .await?;
    Ok(true)
}

/// The error a unit Meridian never placed on the node is kept with, whatever
/// the node says: [`ran_on`] reads it.
const NOT_PLACED: &str = "Meridian doesn't place this unit on this server";

/// Whether `service` runs on `server`, or did: Meridian places it there
/// now, or placed it there once and the node reported its unit. A node's
/// telemetry is taken only for such services; container labels, which
/// anything on the node can set, don't count.
pub async fn ran_on(
    db: impl PgExecutor<'_>,
    server: i64,
    service: i64,
) -> Result<bool, sqlx::Error> {
    sqlx::query_scalar::<_, bool>(
        "SELECT EXISTS (SELECT 1 FROM services WHERE id = $2 AND server_id = $1)
             OR EXISTS (SELECT 1 FROM unit_reports
                        WHERE server_id = $1 AND unit_key = $3
                          AND error IS DISTINCT FROM $4)",
    )
    .bind(server)
    .bind(service)
    .bind(key(service))
    .bind(NOT_PLACED)
    .fetch_one(db)
    .await
}

/// What a node may report about: the services Meridian places on it, and
/// the units it was told to remove.
struct Units {
    /// The services placed on the node.
    placed: HashSet<i64>,
    /// The node's units as last reported: their status, and whether
    /// Meridian placed them there (their error isn't [`NOT_PLACED`]).
    reported: HashMap<String, (String, bool)>,
}

impl Units {
    async fn load(conn: &mut PgConnection, server_id: i64) -> Result<Self, sqlx::Error> {
        let placed = sqlx::query_scalar::<_, i64>("SELECT id FROM services WHERE server_id = $1")
            .bind(server_id)
            .fetch_all(&mut *conn)
            .await?
            .into_iter()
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

    /// The status `unit` is kept with, and whether Meridian placed it on the
    /// node, so the node's own error is kept with it; `None` when it isn't
    /// kept:
    /// - the unit of a service placed on the node, for one of that
    ///   service's deployments, as reported;
    /// - a unit the node is removing, only as removed or failed, placed as
    ///   it was;
    /// - any other unit the node runs, as failed and not placed, so the
    ///   node is told to remove it (a service moved or deleted before the
    ///   node's first word), no route ever leads to it, and its telemetry
    ///   isn't taken.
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

/// The reported proxy address when it is an address on the node's own
/// container subnet, at the proxy's mesh port; else none.
fn proxy_address(server: &Server, reported: &str) -> Option<String> {
    if reported.is_empty() || server.deleted_at.is_some() || server.mesh_index.is_none() {
        return None;
    }
    let addr = reported.parse::<SocketAddr>().ok()?;
    let on_subnet = server
        .node_index
        .is_some_and(|node| contains(&subnet(node), addr.ip()));
    (on_subnet && addr.port() == PROXY_MESH_PORT).then(|| addr.to_string())
}

/// Whether the IPv4 prefix `subnet`, such as `10.211.2.0/24`, holds `ip`.
fn contains(subnet: &str, ip: IpAddr) -> bool {
    let IpAddr::V4(ip) = ip else { return false };
    let Some((network, bits)) = subnet.split_once('/') else {
        return false;
    };
    let (Ok(network), Ok(bits)) = (network.parse::<Ipv4Addr>(), bits.parse::<u32>()) else {
        return false;
    };
    if bits > 32 {
        return false;
    }
    let mask = u32::MAX.checked_shl(32 - bits).unwrap_or(0);
    u32::from(ip) & mask == u32::from(network) & mask
}
