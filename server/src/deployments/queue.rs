use sqlx::PgConnection;
use time::OffsetDateTime;
use uuid::Uuid;

use super::row::{self, Deployment, New};
use super::variables::snapshot;
use super::{DeployError, Kind, Status, first_line};
use crate::registry;
use crate::service::{self, SourceKind};
use crate::store::Store;
use crate::vault::Vault;

#[derive(Clone, Debug)]
pub struct Request<'a> {
    pub service_id: Uuid,
    pub kind: Kind,
    pub sha: Option<&'a str>,
    pub message: Option<&'a str>,
    pub image: Option<&'a str>,
    pub actor: Option<Uuid>,
}

pub async fn queue(
    store: &Store,
    vault: &Vault,
    request: &Request<'_>,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let deployment = queue_tx(&mut tx, vault, request, now).await?;
    tx.commit().await?;
    Ok(deployment)
}

pub async fn queue_tx(
    conn: &mut PgConnection,
    vault: &Vault,
    request: &Request<'_>,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    enqueue(conn, vault, request, true, now).await
}

/// Builds of an older commit leave the last head alone, or the poller would take the branch head as a new push.
pub(super) async fn enqueue(
    conn: &mut PgConnection,
    vault: &Vault,
    request: &Request<'_>,
    branch_head: bool,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let svc = service::get(&mut *conn, request.service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let variables = snapshot(conn, vault, svc.id).await?;
    let source = &svc.settings.source;
    let (image, status, head) = if source.kind == SourceKind::Image {
        let pinned = source
            .image
            .as_deref()
            .zip(request.image)
            .filter(|(image, pinned)| registry::pins(image, pinned));
        let Some((_, pinned)) = pinned else {
            return Err(DeployError::SourceChanged);
        };
        (Some(pinned), Status::Deploying, Some(pinned))
    } else {
        (None, Status::Queued, request.sha)
    };
    let deployment = row::create(
        conn,
        New {
            service_id: svc.id,
            actor_id: request.actor,
            kind: request.kind,
            commit_sha: request.sha,
            commit_message: request.message.and_then(first_line),
            image,
            settings: &svc.settings,
            variables: Some(&variables),
            status,
            created_at: now,
        },
    )
    .await?;
    row::cancel_queued(&mut *conn, svc.id, Some(deployment.id), now).await?;
    if status == Status::Deploying {
        row::cancel_older_deploying(&mut *conn, svc.id, deployment.id, now).await?;
    }
    if branch_head && let Some(head) = head {
        service::set_head(&mut *conn, svc.id, head, now).await?;
    }
    Ok(deployment)
}
