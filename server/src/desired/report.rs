//! What a node reported about its units, kept, and the deployments it
//! settles.

use std::net::{IpAddr, Ipv4Addr, SocketAddr};

use meridian_proto::node::{MAX_ERROR_BYTES, MAX_KEY_BYTES, PROXY_MESH_PORT, Report, UnitStatus};
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::{DesiredError, key};
use crate::deployments::{self, Status, truncate};
use crate::join::{self, JoinError};
use crate::service;
use crate::store::Store;

/// Keeps what server `id` reported about its units, and moves their
/// deployments on: succeeded makes a deploying deployment active and removes
/// the service's earlier ones, or is itself removed under a newer active
/// one; failed fails it, and the previous active deployment keeps serving.
/// It also keeps where the node's proxy is, when that is on the node's own
/// container subnet. It says whether anything moved.
pub async fn record(
    store: &Store,
    server_id: i64,
    report: &Report,
    now: OffsetDateTime,
) -> Result<bool, DesiredError> {
    let proxy = proxy_address(store, server_id, &report.proxy).await?;
    let mut moved = false;
    let mut tx = store.write().await?;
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
        let error = (!unit.error.is_empty()).then(|| truncate(&unit.error, MAX_ERROR_BYTES));
        let status = unit.status.as_str();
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
        .bind(status)
        .bind(error)
        .execute(&mut *tx)
        .await?;
        if matches!(unit.status, UnitStatus::Succeeded | UnitStatus::Failed) {
            moved |= settle(
                &mut tx,
                server_id,
                &unit.key,
                unit.deployment,
                unit.status,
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

/// The reported proxy address when it is an address on the node's own
/// container subnet, at the proxy's mesh port; else none.
async fn proxy_address(
    store: &Store,
    server_id: i64,
    reported: &str,
) -> Result<Option<String>, DesiredError> {
    if reported.is_empty() {
        return Ok(None);
    }
    let mesh = match join::mesh(store, server_id).await {
        Ok(mesh) => mesh,
        Err(JoinError::NotFound) => return Ok(None),
        Err(err) => return Err(err.into()),
    };
    let Ok(addr) = reported.parse::<SocketAddr>() else {
        return Ok(None);
    };
    let on_subnet = mesh
        .subnet
        .as_deref()
        .is_some_and(|subnet| contains(subnet, addr.ip()));
    Ok((on_subnet && addr.port() == PROXY_MESH_PORT).then(|| addr.to_string()))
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
