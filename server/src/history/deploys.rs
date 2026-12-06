//! Deploy markers: when deployments of a scope went live in a range.
//!
//! Deployments don't keep when they went live once they are replaced: an
//! active one's `finished_at` is that moment, and a removed one's is when it
//! was replaced. So a removed deployment went live when the deployment
//! before it was replaced: the first removal of an older deployment of the
//! service after it started building. One that never went live has none, or
//! shows with the deployment that replaced it.

use std::collections::HashMap;
use uuid::Uuid;

use time::OffsetDateTime;

use super::ranges::Scope;
use crate::api::model::{DeployMarker, short_id};
use crate::deployments::Status;
use crate::desired;
use crate::store::Store;

/// The most markers a range shows, the newest.
const MAX_DEPLOYS: usize = 200;

/// A deployment row as read, before it becomes a `Live`.
#[derive(sqlx::FromRow)]
struct Row {
    id: Uuid,
    service_id: Uuid,
    status: Status,
    created_at: OffsetDateTime,
    started_at: Option<OffsetDateTime>,
    finished_at: OffsetDateTime,
    service_name: String,
}

/// A deployment that was live after the range began.
struct Live {
    id: Uuid,
    service_id: Uuid,
    active: bool,
    began: i64,
    finished: i64,
    service_name: String,
}

/// The deployments of `scope` that went live in `[from, to)`, oldest first.
pub(super) async fn deploys(
    store: &Store,
    scope: Scope,
    from: i64,
    to: i64,
) -> Result<Vec<DeployMarker>, sqlx::Error> {
    let (mut service, mut project, mut server, mut only) = (None, None, None, None);
    match scope {
        Scope::Fleet => {}
        Scope::Server(id) => server = Some(id),
        Scope::Project(id) => project = Some(id),
        Scope::Service(id) => service = Some(id),
        Scope::Deployment(id) => {
            // Its service's, to find when it went live.
            let of =
                sqlx::query_scalar::<_, Uuid>("SELECT service_id FROM deployments WHERE id = $1")
                    .bind(id)
                    .fetch_optional(store.read())
                    .await?;
            let Some(of) = of else {
                return Ok(Vec::new());
            };
            (service, only) = (Some(of), Some(id));
        }
    }
    // No scope id doesn't filter; a server's are those of the services
    // whose unit (`desired::key`) it reported, placed there. The newest
    // 2,000.
    let rows: Vec<Live> = sqlx::query_as::<_, Row>(
        "SELECT deployments.id, deployments.service_id, deployments.status,
             deployments.created_at, deployments.started_at, deployments.finished_at,
             services.name AS service_name
           FROM deployments JOIN services ON services.id = deployments.service_id
           WHERE deployments.status IN ('active', 'removed') AND deployments.finished_at >= to_timestamp($1::bigint)
             AND ($2::uuid IS NULL OR deployments.service_id = $2)
             AND ($3::uuid IS NULL OR services.project_id = $3)
             AND ($4::uuid IS NULL OR EXISTS (
               SELECT 1 FROM unit_reports
               WHERE unit_reports.server_id = $4
                 AND unit_reports.unit_key = 'svc-' || services.id || '-0'
                 AND unit_reports.error IS DISTINCT FROM $5))
           ORDER BY deployments.id DESC LIMIT 2000",
    )
    .bind(from)
    .bind(service)
    .bind(project)
    .bind(server)
    .bind(desired::NOT_PLACED)
    .fetch_all(store.read())
    .await?
    .into_iter()
    .map(|r| Live {
        id: r.id,
        service_id: r.service_id,
        active: r.status == Status::Active,
        began: r.started_at.unwrap_or(r.created_at).unix_timestamp(),
        finished: r.finished_at.unix_timestamp(),
        service_name: r.service_name,
    })
    .collect();

    let mut removed: HashMap<Uuid, Vec<&Live>> = HashMap::new();
    for row in rows.iter().filter(|r| !r.active) {
        removed.entry(row.service_id).or_default().push(row);
    }
    let mut out: Vec<DeployMarker> = rows
        .iter()
        .filter(|r| only.is_none_or(|only| r.id == only))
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
            (from..to).contains(&at).then(|| DeployMarker {
                at,
                deployment_id: r.id,
                service_id: r.service_id,
                label: format!("{} #{}", r.service_name, short_id(r.id)),
            })
        })
        .collect();
    out.sort_by_key(|d| d.at);
    if out.len() > MAX_DEPLOYS {
        out.drain(..out.len() - MAX_DEPLOYS);
    }
    Ok(out)
}
