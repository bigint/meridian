//! A service's source moving to a new head: a pushed commit, or an image's
//! tag pinned to another digest. The head is recorded, and deploys when it
//! should.

use crate::api::AppState;
use crate::deployments::{self, DeployError, Kind, Request};
use crate::service::{self, Service, SourceKind};
use crate::store;

#[derive(Debug, thiserror::Error)]
pub(super) enum HeadError {
    #[error("record a head")]
    Store(#[from] sqlx::Error),
    #[error("record a head")]
    Deploy(#[from] DeployError),
}

/// What a service's source was seen to move to.
pub(super) struct Seen<'a> {
    /// What becomes the service's last head: the commit, or the image
    /// pinned.
    pub(super) head: &'a str,
    /// The commit, for a repository service.
    pub(super) sha: Option<&'a str>,
    pub(super) message: Option<&'a str>,
    /// The image pinned, for an image service.
    pub(super) image: Option<&'a str>,
    /// Whether it deploys with auto-deploy on: not a commit that asks to
    /// skip, or that changes no file the service watches.
    pub(super) wanted: bool,
}

/// One service's answer to a new head. The head is always recorded; it
/// deploys only with auto-deploy on and not paused, when it is wanted. The
/// service is read again in the write transaction: GitHub or the registry
/// took a while to answer, and meanwhile a rollback may have paused
/// auto-deploy, or the source moved to another branch or image, whose head
/// this isn't. When the last head moved meanwhile, someone else saw a head
/// after this did, maybe a newer one: theirs stands, rather than this one
/// recording an older head over it.
pub(super) async fn consider(
    state: &AppState,
    polled: &Service,
    seen: &Seen<'_>,
) -> Result<(), HeadError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    let Some(svc) = service::get(&mut *tx, polled.id).await? else {
        return Ok(());
    };
    let (source, was) = (&svc.settings.source, &polled.settings.source);
    let same = source.kind == was.kind
        && if source.kind == SourceKind::Repo {
            source.same_branch(was)
        } else {
            source.image == was.image
        };
    if !same || svc.last_head != polled.last_head {
        return Ok(());
    }
    if !svc.settings.auto_deploy || svc.auto_deploy_paused_at.is_some() || !seen.wanted {
        service::set_head(&mut *tx, svc.id, seen.head, now).await?;
        tx.commit().await?;
        return Ok(());
    }
    let request = Request {
        service_id: svc.id,
        kind: Kind::Push,
        sha: seen.sha,
        message: seen.message,
        image: seen.image,
        actor: None,
    };
    match deployments::queue_tx(&mut tx, state.vault.as_ref(), &request, now).await {
        Ok(_) => {}
        // It can't deploy until MERIDIAN_SECRETS_KEY is set: the head is
        // recorded, so the next push tries again. Nothing
        // was written before the variables failed to open.
        Err(DeployError::NoVault) => {
            service::set_head(&mut *tx, svc.id, seen.head, now).await?;
            tx.commit().await?;
            tracing::warn!(
                service = %svc.id,
                head = seen.head,
                "a push can't deploy: the service's variables need MERIDIAN_SECRETS_KEY"
            );
            return Ok(());
        }
        Err(err) => return Err(err.into()),
    }
    tx.commit().await?;
    state.live.changed();
    Ok(())
}
