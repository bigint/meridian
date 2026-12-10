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
/// its own variables and nodes. Pending variables and drafts stay pending. A build on its way
/// takes the new volume and deploys it when it lands; with nothing built yet it is only saved, and
/// the next deploy carries it. Either way it answers `None`. `node`, if given, is where the service
/// runs from now on.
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
    // A picked node is staged for the next deploy, unless this one takes it below.
    sqlx::query(
        "UPDATE services SET draft = $1, draft_nodes = COALESCE($2, draft_nodes) WHERE id = $3",
    )
    .bind(draft)
    .bind(nodes.as_deref())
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
               nodes = COALESCE($3, nodes)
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
        clear_draft_nodes(conn, svc.id, nodes.is_some()).await?;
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
    let nodes = nodes.or_else(|| running.nodes.clone());
    if let Some(nodes) = nodes {
        sqlx::query("UPDATE deployments SET nodes = $1 WHERE id = $2")
            .bind(&nodes)
            .bind(deployment.id)
            .execute(&mut *conn)
            .await?;
        deployment.nodes = Some(nodes);
    }
    clear_draft_nodes(conn, svc.id, node.is_some()).await?;
    Ok(Some(deployment))
}

/// The picked node went out with a deployment: nothing is left staged.
async fn clear_draft_nodes(
    conn: &mut PgConnection,
    service: Uuid,
    picked: bool,
) -> Result<(), sqlx::Error> {
    if !picked {
        return Ok(());
    }
    sqlx::query("UPDATE services SET draft_nodes = NULL WHERE id = $1")
        .bind(service)
        .execute(conn)
        .await
        .map(drop)
}
