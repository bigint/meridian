//! Noticing pushes: every repository service's branch head, read each
//! minute, answered as a push when it moved.

use std::time::Duration;

use crate::api::AppState;
use crate::deployments::{self, DeployError, Kind, Request};
use crate::githost::GitError;
use crate::report::report;
use crate::service::{self, KIND_REPO, Service};
use crate::store;

/// How often each branch head is polled.
pub const POLL_INTERVAL: Duration = Duration::from_mins(1);

#[derive(Debug, thiserror::Error)]
enum PollError {
    #[error(transparent)]
    Git(#[from] GitError),
    #[error("poll")]
    Store(#[from] sqlx::Error),
    #[error("poll")]
    Deploy(#[from] DeployError),
}

/// Reads the branch head of every service with auto-deploy on, and answers
/// it as a push when it moved. A paused service only records the head, for
/// when auto-deploy is turned back on. A service that can't be read is
/// logged and skipped; the rest go on.
pub async fn poll(state: &AppState) -> Result<(), sqlx::Error> {
    for svc in service::auto_deploying(state.store.read()).await? {
        if let Err(err) = poll_one(state, &svc).await {
            tracing::warn!(service = svc.id, error = report(&err), "poll GitHub");
        }
    }
    Ok(())
}

async fn poll_one(state: &AppState, svc: &Service) -> Result<(), PollError> {
    let source = &svc.settings.source;
    let sha = state.git.head_sha(&source.repo, &source.branch).await?;
    if sha.is_empty() || svc.last_head.as_deref() == Some(sha.as_str()) {
        return Ok(());
    }
    let message = match state.git.commits(&source.repo, &source.branch, 1).await {
        Ok(commits) => commits
            .into_iter()
            .next()
            .filter(|c| c.sha == sha)
            .map_or_default(|c| c.message),
        Err(_) => String::new(),
    };
    consider(state, svc, &sha, &message).await
}

/// One service's answer to a new head. The head is always recorded; it
/// deploys only with auto-deploy on and not paused, unless the commit asks
/// to skip. The service is read again in the write transaction: GitHub took
/// a while to answer, and a rollback meanwhile pauses auto-deploy.
async fn consider(
    state: &AppState,
    svc: &Service,
    sha: &str,
    message: &str,
) -> Result<(), PollError> {
    let now = store::now();
    let mut tx = state.store.write().await?;
    let Some(svc) = service::get(&mut *tx, svc.id).await? else {
        return Ok(());
    };
    let settings = &svc.settings;
    if settings.source.kind != KIND_REPO || svc.last_head.as_deref() == Some(sha) {
        return Ok(());
    }
    if !settings.auto_deploy || svc.auto_deploy_paused_at.is_some() || deployments::skip_ci(message)
    {
        service::set_head(&mut *tx, svc.id, sha, now).await?;
        tx.commit().await?;
        return Ok(());
    }
    let request = Request {
        service_id: svc.id,
        kind: Kind::Push,
        sha,
        message,
        actor: None,
    };
    deployments::queue_tx(&mut tx, state.vault.as_ref(), &request, now).await?;
    tx.commit().await?;
    state.live.changed();
    Ok(())
}
