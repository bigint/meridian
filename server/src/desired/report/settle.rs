use std::collections::HashSet;
use uuid::Uuid;

use meridian_proto::node::{UNIT_TIMEOUT, UnitStatus};
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::NOT_PLACED;
use crate::deployments::{self, Status};
use crate::desired::{Started, heard_since, key, node_heard};
use crate::placement::{self, Fleet};
use crate::servers::Server;
use crate::service;

const TIMED_OUT: &str = "Not every node finished it in 30 minutes.";

#[derive(sqlx::FromRow)]
struct Reported {
    server_id: Uuid,
    #[sqlx(try_from = "String")]
    status: UnitStatus,
    error: Option<String>,
}

pub(super) async fn settle(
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
    let reports = unit_reports(&mut *conn, svc.id, d.id).await?;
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
    let busy = busy_nodes(&mut *conn, &targets[..], now, started).await?;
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
    if newer_active(&mut *conn, svc.id, d.id).await? > 0 {
        deployments::set_status(&mut *conn, d.id, Status::Cancelled, None, now).await?;
        return Ok(true);
    }
    go_live(conn, &d, now).await?;
    Ok(true)
}

async fn unit_reports(
    conn: &mut PgConnection,
    service_id: Uuid,
    deployment_id: Uuid,
) -> Result<Vec<Reported>, sqlx::Error> {
    sqlx::query_as::<_, Reported>(
        "SELECT server_id, status, error FROM unit_reports
         WHERE unit_key = $1 AND deployment_id = $2 AND error IS DISTINCT FROM $3
         ORDER BY server_id",
    )
    .bind(key(service_id))
    .bind(deployment_id)
    .bind(NOT_PLACED)
    .fetch_all(&mut *conn)
    .await
}

// Nodes apply units one at a time, so a busy one gets here later; a start older than UNIT_TIMEOUT means it died.
async fn busy_nodes(
    conn: &mut PgConnection,
    targets: &[Uuid],
    now: OffsetDateTime,
    started: Started,
) -> Result<HashSet<Uuid>, sqlx::Error> {
    Ok(sqlx::query_scalar::<_, Uuid>(
        "SELECT DISTINCT server_id FROM unit_reports
         WHERE status = 'applying' AND server_id = ANY($1)
           AND CASE WHEN reported_at >= $4 THEN GREATEST(reported_at, $2) ELSE reported_at END > $3",
    )
    .bind(targets)
    .bind(started.at)
    .bind(now - UNIT_TIMEOUT)
    .bind(started.alive_from(UNIT_TIMEOUT))
    .fetch_all(&mut *conn)
    .await?
    .into_iter()
    .collect())
}

// A newer active deployment wins: one service, one active.
async fn newer_active(
    conn: &mut PgConnection,
    service_id: Uuid,
    deployment_id: Uuid,
) -> Result<i64, sqlx::Error> {
    sqlx::query_scalar::<_, i64>(
        "SELECT COUNT(*) FROM deployments WHERE service_id = $1 AND id > $2 AND status = 'active'",
    )
    .bind(service_id)
    .bind(deployment_id)
    .fetch_one(&mut *conn)
    .await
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
    // Its regions and nodes become the service's, so a later deployment that moves nothing runs
    // there too.
    if let Some(regions) = &d.regions {
        placement::set_wants(&mut *conn, d.service_id, &regions.0).await?;
    }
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
