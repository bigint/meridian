//! A service asks for a count of copies in each region; placement picks the servers.

use std::cmp::Reverse;
use std::collections::HashMap;
use uuid::Uuid;

use serde::{Deserialize, Serialize};
use sqlx::PgConnection;
use ts_rs::TS;

use super::Fleet;
use crate::regions;
use crate::servers::Server;

/// Copies of a service in one region.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize, TS)]
pub struct Want {
    pub region: String,
    pub count: u32,
}

/// The servers a service runs on for these wants, in id order.
///
/// In each region it keeps its copies on servers not dead, then adds the best other servers not
/// dead, then keeps copies on dead servers when nothing else is left, so a copy returns with its
/// server and never moves back. It never adds a dead server. Copies on servers with no region stay while those aren't dead. One with a
/// volume runs one copy in the first region: it keeps its server whenever that is in the region,
/// dead or not, as its data is there; otherwise it takes the best server in the region and the
/// deploy moves the data.
pub fn choose(fleet: &Fleet, wants: &[Want], current: &[Uuid], with_volume: bool) -> Vec<Uuid> {
    let runs = |n: &Server| current.contains(&n.id);
    let dead = |n: &Server| fleet.dead.contains(&n.id);
    // The key pin has always used, best first.
    let best = |n: &Server| {
        Reverse((
            !dead(n),
            !fleet.stale.contains(&n.id),
            n.memory_free.unwrap_or(0),
        ))
    };
    let mut out: Vec<Uuid> = if with_volume {
        Vec::new()
    } else {
        fleet
            .nodes
            .iter()
            .filter(|n| n.region().is_none() && runs(n) && !dead(n))
            .map(|n| n.id)
            .collect()
    };
    let wants = if with_volume {
        wants.get(..1).unwrap_or_default()
    } else {
        wants
    };
    for want in wants {
        let mut here: Vec<&Server> = fleet
            .nodes
            .iter()
            .filter(|n| n.region() == Some(want.region.as_str()) && (runs(n) || !dead(n)))
            .collect();
        let count = if with_volume {
            here.sort_by_key(|n| (!runs(n), best(n), n.id));
            1
        } else {
            here.sort_by_key(|n| (dead(n), !runs(n), best(n), n.id));
            want.count as usize
        };
        out.extend(here.iter().take(count).map(|n| n.id));
    }
    out.sort_unstable();
    out.dedup();
    out
}

/// One copy in the region with the most live servers; equals go to the first in the list.
pub fn default_want(fleet: &Fleet) -> Option<Want> {
    regions::ALL
        .iter()
        .map(|r| {
            let servers = fleet
                .nodes
                .iter()
                .filter(|n| n.region() == Some(r.code))
                .count();
            (r, servers)
        })
        .filter(|(_, servers)| *servers > 0)
        // max_by_key keeps the last of equals, so walk from the end of the list.
        .rev()
        .max_by_key(|(_, servers)| *servers)
        .map(|(r, _)| Want {
            region: r.code.to_owned(),
            count: 1,
        })
}

/// The regions a service is set to, by code.
pub(crate) async fn wants(
    conn: &mut PgConnection,
    service: Uuid,
) -> Result<Vec<Want>, sqlx::Error> {
    let rows = sqlx::query_as::<_, (String, i32)>(
        "SELECT region, count FROM service_regions WHERE service_id = $1 ORDER BY region",
    )
    .bind(service)
    .fetch_all(conn)
    .await?;
    Ok(rows.into_iter().map(want).collect())
}

/// Every service's regions, by code.
pub(super) async fn all_wants(
    conn: &mut PgConnection,
) -> Result<HashMap<Uuid, Vec<Want>>, sqlx::Error> {
    let rows = sqlx::query_as::<_, (Uuid, String, i32)>(
        "SELECT service_id, region, count FROM service_regions ORDER BY service_id, region",
    )
    .fetch_all(conn)
    .await?;
    let mut out: HashMap<Uuid, Vec<Want>> = HashMap::new();
    for (service, region, count) in rows {
        out.entry(service).or_default().push(want((region, count)));
    }
    Ok(out)
}

pub(crate) async fn set_wants(
    conn: &mut PgConnection,
    service: Uuid,
    wants: &[Want],
) -> Result<(), sqlx::Error> {
    let regions: Vec<&str> = wants.iter().map(|w| w.region.as_str()).collect();
    let counts: Vec<i32> = wants
        .iter()
        .map(|w| i32::try_from(w.count).unwrap_or(i32::MAX))
        .collect();
    sqlx::query("DELETE FROM service_regions WHERE service_id = $1")
        .bind(service)
        .execute(&mut *conn)
        .await?;
    sqlx::query(
        "INSERT INTO service_regions (service_id, region, count)
         SELECT $1, region, count FROM unnest($2::text[], $3::int[]) AS w (region, count)",
    )
    .bind(service)
    .bind(&regions)
    .bind(&counts)
    .execute(&mut *conn)
    .await?;
    Ok(())
}

fn want((region, count): (String, i32)) -> Want {
    Want {
        region,
        count: count.unsigned_abs(),
    }
}
