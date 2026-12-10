mod server;
mod settle;
mod units;

use std::collections::{BTreeSet, HashSet};
use std::time::Duration;
use uuid::Uuid;

use meridian_proto::node::{MAX_ERROR_BYTES, Report, UnitStatus, VolumeSize};
use sqlx::PgConnection;
use time::OffsetDateTime;

use self::server::{connectors, note_server, notes_change, proxy_address, unit_address};
use self::settle::settle;
use self::units::Units;
use super::{DesiredError, Started, key};
use crate::cloudflare;
use crate::deployments::truncate;
use crate::placement::{self, Fleet, Targets};
use crate::servers::Server;
use crate::store::{Scope, Store};

pub const SWEEP_EVERY: Duration = Duration::from_secs(15);
/// Counted from when the image was ready or this process started, whichever is later.
const DEPLOY_TIMEOUT: Duration = Duration::from_mins(30);

/// Sizes only touch this node's own rows, and no change event: the node's lock, not the fleet's.
async fn note_volumes(
    store: &Store,
    server_id: Uuid,
    volumes: &[VolumeSize],
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let keys: Vec<&str> = volumes.iter().map(|v| v.key.as_str()).collect();
    let bytes: Vec<i64> = volumes
        .iter()
        .map(|v| i64::try_from(v.bytes).unwrap_or(i64::MAX))
        .collect();
    let mut tx = store.write_in(Scope::Server(server_id)).await?;
    sqlx::query(
        "UPDATE unit_reports u SET volume_bytes = m.bytes, volume_measured_at = $4
           FROM unnest($2::text[], $3::bigint[]) AS m(key, bytes)
           WHERE u.server_id = $1 AND u.unit_key = m.key",
    )
    .bind(server_id)
    .bind(&keys)
    .bind(&bytes)
    .bind(now)
    .execute(&mut *tx)
    .await?;
    tx.commit().await
}

/// Only units of services that target the node are kept as reported: a serving unit routes traffic there.
/// A report that changes nothing, such as the node's connector heartbeat, writes nothing.
pub async fn record(
    store: &Store,
    server: &Server,
    report: &Report,
    now: OffsetDateTime,
    started: Started,
) -> Result<bool, DesiredError> {
    let server_id = server.id;
    let proxy = proxy_address(server, report.proxy.as_deref());
    // Before the fleet loads, so settle counts this node as heard.
    store.presence().heard_node(server_id, now);
    if !report.volumes.is_empty() {
        note_volumes(store, server_id, &report.volumes, now).await?;
    }
    if report.units.is_empty() && !notes_change(server, proxy.as_deref()) {
        let reported = report
            .connectors
            .as_deref()
            .filter(|_| server.deleted_at.is_none())
            .map(connectors);
        match reported {
            None => return Ok(false),
            Some(reported)
                if cloudflare::rows::same_connectors(store.read(), server_id, &reported)
                    .await? =>
            {
                store.presence().heard_connectors(server_id, now);
                return Ok(false);
            }
            Some(_) => {}
        }
    }
    let mut moved = false;
    let mut tx = store.write().await?;
    let mut targets = Targets::load(&mut tx).await?;
    store.presence().overlay_all(&mut targets.fleet.nodes);
    let units = Units::load(&mut tx, server_id, &targets).await?;
    moved |= note_server(&mut tx, server, proxy).await?;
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
               reported_at = excluded.reported_at,
               volume_bytes = CASE WHEN unit_reports.deployment_id = excluded.deployment_id
                 THEN unit_reports.volume_bytes END,
               volume_measured_at = CASE WHEN unit_reports.deployment_id = excluded.deployment_id
                 THEN unit_reports.volume_measured_at END",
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
    let repinned = placement::repin(store, now, started).await? > 0;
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
    let mut fleet = Fleet::load(&mut tx).await?;
    store.presence().overlay_all(&mut fleet.nodes);
    let mut moved = repinned;
    for (id, overdue) in deploying {
        moved |= settle(&mut tx, &fleet, id, now, started, overdue).await?;
    }
    tx.commit().await?;
    Ok(moved)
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

/// [`ran_on`] for many services at once.
pub async fn ran_on_all(
    conn: &mut PgConnection,
    server: Uuid,
    services: &[Uuid],
) -> Result<HashSet<Uuid>, sqlx::Error> {
    if services.is_empty() {
        return Ok(HashSet::new());
    }
    let keys: Vec<String> = services.iter().map(|service| key(*service)).collect();
    let reported: HashSet<String> = sqlx::query_scalar::<_, String>(
        "SELECT unit_key FROM unit_reports
         WHERE server_id = $1 AND unit_key = ANY($2) AND error IS DISTINCT FROM $3",
    )
    .bind(server)
    .bind(&keys)
    .bind(NOT_PLACED)
    .fetch_all(&mut *conn)
    .await?
    .into_iter()
    .collect();
    let mut ran: HashSet<Uuid> = services
        .iter()
        .copied()
        .filter(|service| reported.contains(&key(*service)))
        .collect();
    if ran.len() < services.len() {
        let targets = Targets::load(conn).await?;
        ran.extend(
            services
                .iter()
                .copied()
                .filter(|service| targets.runs(*service, server)),
        );
    }
    Ok(ran)
}
