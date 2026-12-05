//! Queueing a deployment of a service as it is set now.

use serde_json::json;
use sqlx::PgConnection;
use time::OffsetDateTime;
use uuid::Uuid;

use super::row::{self, Deployment, New};
use super::variables::snapshot;
use super::{DeployError, Kind, Status, first_line, short};
use crate::events::{self, Event, Subject, SubjectType};
use crate::registry;
use crate::service::{self, KIND_IMAGE};
use crate::store::Store;
use crate::vault::Vault;

/// What to deploy.
#[derive(Clone, Debug)]
pub struct Request<'a> {
    pub service_id: Uuid,
    pub kind: Kind,
    /// The commit, for a repository service; empty for an image service.
    pub sha: &'a str,
    pub message: &'a str,
    /// For an image service, its image pinned to the digest its tag names,
    /// as `registry::pin` read it just now, outside the transaction; empty
    /// for a repository service.
    pub image: &'a str,
    /// Who asked; `None` is Meridian itself, for a push.
    pub actor: Option<Uuid>,
}

/// [`queue_tx`] in a write transaction of its own.
pub async fn queue(
    store: &Store,
    vault: Option<&Vault>,
    request: &Request<'_>,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let deployment = queue_tx(&mut tx, vault, request, now).await?;
    tx.commit().await?;
    Ok(deployment)
}

/// Snapshots the service's settings and variables into a new deployment and
/// cancels the service's other queued ones. A repository service's
/// deployment is queued for a builder, and its commit, the branch's head as
/// just read, becomes the service's last head; an image service's goes
/// straight to deploying, with the request's pinned image, which becomes
/// its last head, so every node runs the same image and a rollback runs it
/// again, and it replaces the service's older deploying ones. A pinned
/// image that isn't the settings' image pinned, since they changed after it
/// was read, is [`DeployError::SourceChanged`]. Pass a write transaction.
pub async fn queue_tx(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    request: &Request<'_>,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    enqueue(conn, vault, request, true, now).await
}

/// [`queue_tx`], which keeps the commit, or the pinned image, as the
/// service's last head only when it is the `branch_head`. A build of a
/// commit some deployment already has leaves the last head alone: it may be
/// older than the branch's, and the poller would take the branch's as a new
/// push.
pub(super) async fn enqueue(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    request: &Request<'_>,
    branch_head: bool,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let svc = service::get(&mut *conn, request.service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let variables = snapshot(conn, vault, svc.id).await?;
    let source = &svc.settings.source;
    let (image, status, head) = if source.kind == KIND_IMAGE {
        if !registry::pins(&source.image, request.image) {
            return Err(DeployError::SourceChanged);
        }
        (request.image, Status::Deploying, request.image)
    } else {
        ("", Status::Queued, request.sha)
    };
    let deployment = row::create(
        conn,
        New {
            service_id: svc.id,
            actor_id: request.actor,
            kind: request.kind,
            commit_sha: request.sha,
            commit_message: first_line(request.message),
            image,
            settings: &svc.settings,
            variables: variables.as_deref(),
            status,
            created_at: now,
        },
    )
    .await?;
    row::cancel_queued(&mut *conn, svc.id, deployment.id, now).await?;
    if status == Status::Deploying {
        // A newer image replaces older ones not yet running, as a build's
        // does when it lands.
        row::cancel_older_deploying(&mut *conn, svc.id, deployment.id, now).await?;
    }
    if branch_head && !head.is_empty() {
        service::set_head(&mut *conn, svc.id, head, now).await?;
    }
    let mut summary = format!("Queued a deployment of {}", svc.name);
    if !request.sha.is_empty() {
        summary = format!("{summary} at {}", short(request.sha));
    }
    let mut details = events::summary(summary);
    details.insert("deployment_id".to_owned(), json!(deployment.id));
    details.insert("kind".to_owned(), json!(request.kind.as_str()));
    events::record(
        &mut *conn,
        Event {
            action: "deployment.queued",
            actor: request.actor,
            subject: Some(Subject {
                kind: SubjectType::Service,
                id: svc.id,
            }),
            details,
            at: now,
        },
    )
    .await?;
    Ok(deployment)
}
