//! Applying a service's staged changes, and redeploying it as it is set.

use serde_json::json;
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::queue::{Request, queue_tx};
use super::row::{self, Deployment, New};
use super::variables::{pending_variables, snapshot};
use super::{DeployError, Kind, Status};
use crate::events::{self, Event, Subject, SubjectType};
use crate::service::{self, KIND_REPO, Service, Settings, Source};
use crate::store::Store;
use crate::vault::Vault;

/// A branch's newest commit, as GitHub has it now.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Head {
    pub sha: String,
    pub message: String,
}

/// What applying a service's staged changes would do.
struct Staged {
    next: Settings,
    /// Whether a repository service builds a branch head.
    build: bool,
}

/// Reads what applying `svc`'s staged changes would do:
/// [`DeployError::NothingToApply`] when nothing is staged.
async fn stage(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    svc: &Service,
) -> Result<Staged, DeployError> {
    let pending = pending_variables(conn, vault, svc).await?;
    let old = &svc.settings.0;
    let next = match &svc.draft {
        Some(draft) => draft.0.clone(),
        None if pending => old.clone(),
        None => return Err(DeployError::NothingToApply),
    };
    let has_image = row::active(&mut *conn, svc.id)
        .await?
        .is_some_and(|d| !d.image.is_empty());
    let build = next.source.kind == KIND_REPO && (old.needs_build(&next) || !has_image);
    Ok(Staged { next, build })
}

/// Whether applying the service's staged changes builds a branch head, and
/// from which source, so the caller can read that head from GitHub for
/// [`apply`].
pub async fn build_source(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    service_id: i64,
) -> Result<(Source, bool), DeployError> {
    let svc = service::get(&mut *conn, service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let staged = stage(conn, vault, &svc).await?;
    Ok((staged.next.source, staged.build))
}

/// Promotes the service's staged settings. When they need a new image it
/// queues a build of `head`, read from `source` by [`build_source`], which
/// becomes the service's last head, or of the last head when `head` is
/// `None`. Otherwise, variables included, it deploys the active image again
/// with the new settings, since a build never sees the variables. When the
/// staged repository or branch is no longer `source`'s,
/// [`DeployError::SourceChanged`].
pub async fn apply(
    store: &Store,
    vault: Option<&Vault>,
    service_id: i64,
    actor: i64,
    head: Option<(&Source, &Head)>,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let mut svc = service::get(&mut *tx, service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let staged = stage(&mut tx, vault, &svc).await?;
    let head = match head {
        Some((source, head)) if staged.build => {
            if !staged.next.source.same_branch(source) {
                return Err(DeployError::SourceChanged);
            }
            Some(head)
        }
        _ => None,
    };
    if let Some(draft) = svc.draft.take() {
        service::set_settings(&mut *tx, svc.id, &draft, now).await?;
        svc.settings = draft;
    }
    let deployment = redeploy_tx(
        &mut tx,
        vault,
        &svc,
        Redeploy {
            kind: Kind::Manual,
            actor,
            build: staged.build,
            head,
        },
        now,
    )
    .await?;
    tx.commit().await?;
    Ok(deployment)
}

/// Deploys the service again as it is set now: the active image with the
/// current settings and variables, or a build of the last head when a
/// repository service has no image yet.
pub async fn redeploy(
    store: &Store,
    vault: Option<&Vault>,
    service_id: i64,
    actor: i64,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let svc = service::get(&mut *tx, service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let deployment = redeploy_tx(
        &mut tx,
        vault,
        &svc,
        Redeploy {
            kind: Kind::Redeploy,
            actor,
            build: false,
            head: None,
        },
        now,
    )
    .await?;
    tx.commit().await?;
    Ok(deployment)
}

/// How [`redeploy_tx`] deploys.
struct Redeploy<'a> {
    /// What the deployment is recorded as, whether it builds or not.
    kind: Kind,
    actor: i64,
    /// Whether a repository service builds, even with an active image.
    build: bool,
    /// The commit to build; `None` is the service's last head.
    head: Option<&'a Head>,
}

/// Deploys `svc`'s settings as stored. A repository service builds the
/// head, or its last head, when asked to or when it has no active image; an
/// image service always takes its settings' image.
async fn redeploy_tx(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    svc: &Service,
    how: Redeploy<'_>,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let Redeploy {
        kind,
        actor,
        build,
        head,
    } = how;
    let active = row::active(&mut *conn, svc.id).await?;
    let is_repo = svc.settings.source.kind == KIND_REPO;
    let running = active
        .as_ref()
        .filter(|d| is_repo && !build && !d.image.is_empty());
    let Some(running) = running else {
        let last = svc.last_head.as_deref().unwrap_or_default();
        let (sha, message) = match head {
            Some(head) if is_repo => (head.sha.as_str(), head.message.as_str()),
            _ => {
                let message = active
                    .as_ref()
                    .filter(|d| d.commit_sha == last)
                    .map_or("", |d| d.commit_message.as_str());
                (last, message)
            }
        };
        let request = Request {
            service_id: svc.id,
            kind,
            sha,
            message,
            actor: Some(actor),
        };
        return queue_tx(conn, vault, &request, now).await;
    };
    let variables = snapshot(conn, vault, svc.id).await?;
    row::cancel_queued(&mut *conn, svc.id, 0, now).await?;
    let deployment = row::create(
        conn,
        New {
            service_id: svc.id,
            actor_id: Some(actor),
            kind,
            commit_sha: &running.commit_sha,
            commit_message: &running.commit_message,
            image: &running.image,
            settings: &svc.settings,
            variables: variables.as_deref(),
            status: Status::Deploying,
            created_at: now,
        },
    )
    .await?;
    let mut details = events::summary(format!("Redeployed {}", svc.name));
    details.insert("deployment_id".to_owned(), json!(deployment.id));
    details.insert("kind".to_owned(), json!(kind.as_str()));
    events::record(
        &mut *conn,
        Event {
            action: "deployment.queued",
            actor: Some(actor),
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
