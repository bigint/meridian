use crate::api::AppState;
use crate::deployments::{self, DeployError, Kind, Request};
use crate::service::{self, Service};
use crate::store;

#[derive(Debug, thiserror::Error)]
pub(super) enum HeadError {
    #[error("record a head")]
    Store(#[from] sqlx::Error),
    #[error("record a head")]
    Deploy(#[from] DeployError),
}

pub(super) struct Seen<'a> {
    pub(super) sha: &'a str,
    pub(super) message: Option<&'a str>,
    pub(super) wanted: bool,
}

// Read again in the write transaction: GitHub was slow, and a pause or newer head may have landed.
pub(super) async fn consider(
    state: &AppState,
    seen_by: &Service,
    seen: &Seen<'_>,
) -> Result<(), HeadError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    let Some(svc) = service::get(&mut *tx, seen_by.id).await? else {
        return Ok(());
    };
    let (source, was) = (&svc.settings.source, &seen_by.settings.source);
    if source.kind != was.kind || !source.same_branch(was) || svc.last_head != seen_by.last_head {
        return Ok(());
    }
    if !svc.settings.auto_deploy || svc.auto_deploy_paused_at.is_some() || !seen.wanted {
        service::set_head(&mut *tx, svc.id, seen.sha, now).await?;
        tx.commit().await?;
        return Ok(());
    }
    let request = Request {
        service_id: svc.id,
        kind: Kind::Push,
        sha: Some(seen.sha),
        message: seen.message,
        image: None,
        actor: None,
    };
    deployments::queue_tx(&mut tx, &state.vault, &request, now).await?;
    tx.commit().await?;
    state.live.publish(state.service_topics(svc.id));
    Ok(())
}
