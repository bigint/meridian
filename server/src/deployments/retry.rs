//! Retrying a build that failed or was cancelled.

use time::OffsetDateTime;
use uuid::Uuid;

use super::queue::{Request, enqueue};
use super::row::{self, Deployment};
use super::{DeployError, Kind, Status};
use crate::service::{self, SourceKind};
use crate::store::Store;
use crate::vault::Vault;

/// Builds a failed or cancelled deployment's commit again, with the
/// service's settings and variables as they are now. Only a deployment of a
/// repository service, from the repository and branch it still builds, has
/// a commit to build (one from another branch would deploy that branch's
/// code under this one's settings), and only while nothing newer is on its
/// way or live: building it then would replace newer code, or undo a
/// rollback ([`DeployError::NotRetryable`]). The service's last head stays
/// as it is: the commit may be older than the branch's.
pub async fn retry(
    store: &Store,
    vault: Option<&Vault>,
    deployment_id: Uuid,
    actor: Uuid,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let old = row::get(&mut *tx, deployment_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let svc = service::get(&mut *tx, old.service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let source = &svc.settings.source;
    let retryable = matches!(old.status, Status::Failed | Status::Cancelled)
        && old.commit_sha.is_some()
        && source.kind == SourceKind::Repo
        && old.settings.source.same_branch(source);
    if !retryable {
        return Err(DeployError::NotRetryable);
    }
    let superseded = row::coming(&mut *tx, svc.id, Some(old.id)).await?.is_some()
        || row::active(&mut *tx, svc.id)
            .await?
            .is_some_and(|active| active.id > old.id);
    if superseded {
        return Err(DeployError::NotRetryable);
    }
    let request = Request {
        service_id: svc.id,
        kind: Kind::Redeploy,
        sha: old.commit_sha.as_deref(),
        message: old.commit_message.as_deref(),
        image: None,
        actor: Some(actor),
    };
    let deployment = enqueue(&mut tx, vault, &request, false, now).await?;
    tx.commit().await?;
    Ok(deployment)
}
