//! Queueing a deployment of a service as it is set now.

use serde_json::json;
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::row::{self, Deployment, New};
use super::variables::snapshot;
use super::{DeployError, Kind, Status, first_line, short};
use crate::events::{self, Event, Subject, SubjectType};
use crate::service::{self, KIND_IMAGE};
use crate::store::Store;
use crate::vault::Vault;

/// What to deploy.
#[derive(Clone, Debug)]
pub struct Request<'a> {
    pub service_id: i64,
    pub kind: Kind,
    /// The commit, for a repository service; empty for an image service.
    pub sha: &'a str,
    pub message: &'a str,
    /// Who asked; `None` is Meridian itself, for a push.
    pub actor: Option<i64>,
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
/// straight to deploying, with the settings' image. Pass a write
/// transaction.
pub async fn queue_tx(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    request: &Request<'_>,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    enqueue(conn, vault, request, true, now).await
}

/// [`queue_tx`], which keeps the commit as the service's last head only
/// when it is the `branch_head`. A build of a commit some deployment already
/// has leaves the last head alone: it may be older than the branch's, and
/// the poller would take the branch's as a new push.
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
    let (image, status) = if source.kind == KIND_IMAGE {
        (source.image.as_str(), Status::Deploying)
    } else {
        ("", Status::Queued)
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
    let mut summary = format!("Queued a deployment of {}", svc.name);
    if !request.sha.is_empty() {
        if branch_head {
            service::set_head(&mut *conn, svc.id, request.sha, now).await?;
        }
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
