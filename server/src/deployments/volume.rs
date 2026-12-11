use sqlx::PgConnection;
use sqlx::types::Json;
use time::OffsetDateTime;
use uuid::Uuid;

use super::row::{self, Deployment, New};
use super::{DeployError, Kind, Status};
use crate::service::{self, Service, Settings};

/// A service's volume: where it's mounted and its id.
#[derive(Clone, Debug)]
pub struct Volume {
    pub path: String,
    pub id: Uuid,
}

fn with_volume(settings: &Settings, volume: Option<&Volume>) -> Settings {
    Settings {
        volume_path: volume.map(|v| v.path.clone()),
        volume_id: volume.map(|v| v.id),
        ..settings.clone()
    }
}

/// Sets the service's volume and deploys that alone: the build that runs, or is going out, with
/// its own variables, nodes and regions. Pending variables and drafts stay pending. A build on its
/// way takes the new volume and deploys it when it lands; with nothing built yet it is only saved,
/// and the next deploy carries it. Either way it answers `None`. `node`, if given, is where the
/// service runs from now on: the caller sets its regions to that node's and drops staged ones.
pub async fn change_volume(
    conn: &mut PgConnection,
    svc: &Service,
    volume: Option<&Volume>,
    node: Option<Uuid>,
    actor: Uuid,
    now: OffsetDateTime,
) -> Result<Option<Deployment>, DeployError> {
    service::set_settings(&mut *conn, svc.id, &with_volume(&svc.settings, volume), now).await?;
    let draft = svc.draft.as_ref().map(|d| Json(with_volume(d, volume)));
    let nodes = node.map(|n| vec![n]);
    sqlx::query("UPDATE services SET draft = $1 WHERE id = $2")
        .bind(draft)
        .bind(svc.id)
        .execute(&mut *conn)
        .await?;
    let patch = volume.map_or_else(
        || serde_json::json!({}),
        |v| serde_json::json!({ "volume_path": v.path, "volume_id": v.id }),
    );
    let on_its_way = sqlx::query(
        "UPDATE deployments
           SET settings = (settings - 'volume_path' - 'volume_id') || $1,
               nodes = COALESCE($3, nodes),
               regions = CASE WHEN $3 IS NULL THEN regions END
           WHERE service_id = $2 AND status IN ('queued', 'building')",
    )
    .bind(Json(&patch))
    .bind(svc.id)
    .bind(nodes.as_deref())
    .execute(&mut *conn)
    .await?
    .rows_affected();
    // Deploying now would cancel the build when it lands.
    if on_its_way > 0 {
        return Ok(None);
    }
    let Some(running) = row::current(&mut *conn, svc.id)
        .await?
        .filter(|d| d.image.is_some())
    else {
        return Ok(None);
    };
    let mut deployment = row::create(
        &mut *conn,
        New {
            service_id: svc.id,
            actor_id: Some(actor),
            kind: Kind::Manual,
            commit_sha: running.commit_sha.as_deref(),
            commit_message: running.commit_message.as_deref(),
            image: running.image.as_deref(),
            settings: &with_volume(&running.settings, volume),
            variables: running.variables.as_deref(),
            status: Status::Deploying,
            created_at: now,
        },
    )
    .await?;
    row::cancel_older_deploying(&mut *conn, svc.id, deployment.id, now).await?;
    // Where the running one is, so a move on its way isn't undone.
    let (nodes, regions) = match nodes {
        Some(nodes) => (Some(nodes), None),
        None => (
            running.nodes.clone(),
            (running.status == Status::Deploying)
                .then(|| running.regions.clone())
                .flatten(),
        ),
    };
    if nodes.is_some() || regions.is_some() {
        sqlx::query(
            "UPDATE deployments SET nodes = COALESCE($1, nodes), regions = $2 WHERE id = $3",
        )
        .bind(nodes.as_deref())
        .bind(&regions)
        .bind(deployment.id)
        .execute(&mut *conn)
        .await?;
        if nodes.is_some() {
            deployment.nodes = nodes;
        }
        deployment.regions = regions;
    }
    Ok(Some(deployment))
}
