//! A removed deployment went live when the one before it was first replaced after it started building.

use std::collections::HashMap;
use uuid::Uuid;

use time::OffsetDateTime;

use super::ranges::Scope;
use crate::api::model::DeployMarker;
use crate::deployments::Status;
use crate::store::Store;

const MAX_DEPLOYS: usize = 200;

#[derive(sqlx::FromRow)]
struct Row {
    id: Uuid,
    service_id: Uuid,
    status: Status,
    created_at: OffsetDateTime,
    started_at: Option<OffsetDateTime>,
    finished_at: OffsetDateTime,
}

struct Live {
    id: Uuid,
    service_id: Uuid,
    active: bool,
    began: i64,
    finished: i64,
}

/// Only for a service: a scope of many services can see more deploys than a chart can mark.
pub(super) async fn deploys(
    store: &Store,
    scope: Scope,
    from: i64,
    to: i64,
) -> Result<Vec<DeployMarker>, sqlx::Error> {
    let service = match scope {
        Scope::Fleet | Scope::Server(_) | Scope::Project(_) | Scope::Deployment(_) => {
            return Ok(Vec::new());
        }
        Scope::Service(id) => id,
    };
    let rows: Vec<Live> = sqlx::query_as::<_, Row>(
        "SELECT id, service_id, status, created_at, started_at, finished_at
           FROM deployments
           WHERE status IN ('active', 'removed') AND finished_at >= to_timestamp($1::bigint)
             AND service_id = $2
           ORDER BY id DESC LIMIT 2000",
    )
    .bind(from)
    .bind(service)
    .fetch_all(store.read())
    .await?
    .into_iter()
    .map(|r| Live {
        id: r.id,
        service_id: r.service_id,
        active: r.status == Status::Active,
        began: r.started_at.unwrap_or(r.created_at).unix_timestamp(),
        finished: r.finished_at.unix_timestamp(),
    })
    .collect();

    let mut removed: HashMap<Uuid, Vec<&Live>> = HashMap::new();
    for row in rows.iter().filter(|r| !r.active) {
        removed.entry(row.service_id).or_default().push(row);
    }
    let mut out: Vec<DeployMarker> = rows
        .iter()
        .filter_map(|r| {
            let at = if r.active {
                Some(r.finished)
            } else {
                removed
                    .get(&r.service_id)
                    .into_iter()
                    .flatten()
                    .filter(|p| p.id < r.id && p.finished >= r.began)
                    .map(|p| p.finished)
                    .min()
            }?;
            (from..to).contains(&at).then_some(DeployMarker {
                at,
                deployment_id: r.id,
            })
        })
        .collect();
    out.sort_by_key(|d| d.at);
    if out.len() > MAX_DEPLOYS {
        out.drain(..out.len() - MAX_DEPLOYS);
    }
    Ok(out)
}
