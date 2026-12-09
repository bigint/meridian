use std::collections::HashMap;

use serde::Deserialize;
use time::OffsetDateTime;
use uuid::Uuid;

use super::ranges::{Window, whole_minutes};
use super::{ReadError, fill_in, retention, shorten_secs};
use crate::api::model::{HeaviestBy, HeavyContainer, HistoryRange, PlacementInfo, ServerHeaviest};
use crate::clickhouse::{Client, Params, TABLE_CONTAINER_METRICS_1M, set};
use crate::store::Store;

const SHOWN: usize = 10;
/// Past what's shown: containers gone since can lead the range.
const READ: i64 = 50;

// A whole range needs no finer than the minute rollups.
const HEAVIEST: &str = "SELECT replica, avgMerge(cpu_cores_avg) AS cpu,
  toInt64(avgMerge(mem_used_avg)) AS mem
FROM container_metrics_1m
WHERE server_id = {id:UUID} AND ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64})
GROUP BY replica ORDER BY $order DESC, replica LIMIT {limit:UInt32}";

const UNHEALTHY: &str = "SELECT id, service_id, container_id, name, kind, service, image,
   version, state, health, started_at, deployment_id
 FROM placements WHERE server_id = $1 AND health = 'unhealthy'
 ORDER BY service, name LIMIT 10";

const RUNNING: &str = "SELECT id, service_id, container_id, name, kind, service, image,
   version, state, health, started_at, deployment_id
 FROM placements WHERE server_id = $1 AND state = 'running' AND left(container_id, 12) = ANY($2)";

/// Unhealthy containers lead, then the running ones that used the most over the range.
pub async fn heaviest(
    clickhouse: &Client,
    store: &Store,
    server: Uuid,
    range: HistoryRange,
    by: HeaviestBy,
) -> Result<ServerHeaviest, ReadError> {
    #[derive(clickhouse::Row, Deserialize)]
    struct Use {
        replica: String,
        cpu: f64,
        mem: i64,
    }
    let now = OffsetDateTime::now_utc().unix_timestamp();
    let window = Window::new(range, now);
    let order = match by {
        HeaviestBy::Cpu => "cpu",
        HeaviestBy::Memory => "mem",
    };
    let retention = retention(store).await?;
    let (from, warnings) = shorten_secs(
        &[TABLE_CONTAINER_METRICS_1M],
        window.from,
        now,
        window.step,
        retention,
    );
    let (from, to) = whole_minutes(from, window.to);
    let sql = fill_in(HEAVIEST, &[("order", order)]);
    let mut params = Params::new();
    set(&mut params, "id", server.to_string());
    set(&mut params, "from", from);
    set(&mut params, "to", to);
    set(&mut params, "limit", READ);
    let used: Vec<Use> = clickhouse.query(&sql, &params).await?;

    let db = store.read();
    let unhealthy = sqlx::query_as::<_, Placement>(UNHEALTHY)
        .bind(server)
        .fetch_all(db)
        .await?;
    let replicas: Vec<&str> = used.iter().map(|u| u.replica.as_str()).collect();
    let mut running: HashMap<String, Placement> = sqlx::query_as::<_, Placement>(RUNNING)
        .bind(server)
        .bind(&replicas)
        .fetch_all(db)
        .await?
        .into_iter()
        .map(|p| (replica(&p.container_id).to_owned(), p))
        .collect();

    let measured: HashMap<&str, &Use> = used.iter().map(|u| (u.replica.as_str(), u)).collect();
    let row = |p: Placement| {
        let figures = measured.get(replica(&p.container_id));
        HeavyContainer {
            cpu_cores: figures.map(|u| u.cpu),
            mem_used: figures.map(|u| u.mem),
            placement: p.into(),
        }
    };
    let mut rows = Vec::with_capacity(unhealthy.len() + SHOWN);
    for p in unhealthy {
        running.remove(replica(&p.container_id));
        rows.push(row(p));
    }
    rows.extend(
        used.iter()
            .filter_map(|u| running.remove(&u.replica))
            .take(SHOWN)
            .map(row),
    );
    Ok(ServerHeaviest { rows, warnings })
}

/// As container_metrics names it.
fn replica(container_id: &str) -> &str {
    container_id.get(..12).unwrap_or(container_id)
}

#[derive(sqlx::FromRow)]
struct Placement {
    id: Uuid,
    service_id: Option<Uuid>,
    container_id: String,
    name: String,
    kind: String,
    service: Option<String>,
    image: Option<String>,
    version: Option<String>,
    state: Option<String>,
    health: Option<String>,
    started_at: Option<OffsetDateTime>,
    deployment_id: Option<Uuid>,
}

impl From<Placement> for PlacementInfo {
    fn from(p: Placement) -> Self {
        Self {
            container_id: p.container_id,
            deployment_id: p.deployment_id,
            id: p.id,
            service_id: p.service_id,
            name: p.name,
            kind: p.kind,
            service: p.service,
            image: p.image,
            version: p.version,
            state: p.state,
            health: p.health,
            started_at: p.started_at,
        }
    }
}
