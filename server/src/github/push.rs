use meridian_proto::runtime::report;

use super::heads::{self, HeadError, Seen};
use crate::api::AppState;
use crate::deployments;
use crate::githost::GitError;
use crate::service::{self, Service};

#[derive(Clone, Debug)]
pub struct Push {
    pub repo: String,
    pub branch: String,
    pub before: String,
    pub after: String,
    pub message: Option<String>,
}

#[derive(Debug, thiserror::Error)]
enum PushError {
    #[error(transparent)]
    Git(#[from] GitError),
    #[error("push")]
    Head(#[from] HeadError),
}

pub async fn on_push(state: &AppState, push: &Push) {
    let services = match service::auto_deploying(state.store.read()).await {
        Ok(services) => services,
        Err(err) => {
            tracing::error!(error = report(&err), "read the services a push moves");
            return;
        }
    };
    for svc in services.iter().filter(|svc| {
        svc.settings.source.branch().is_some_and(|(repo, branch)| {
            repo.eq_ignore_ascii_case(&push.repo) && branch == push.branch
        })
    }) {
        if let Err(err) = answer(state, svc, push).await {
            tracing::warn!(service = %svc.id, error = report(&err), "answer a push");
        }
    }
}

// A push not from the last head seen may be out of order, so GitHub is asked for the branch's head.
async fn answer(state: &AppState, svc: &Service, push: &Push) -> Result<(), PushError> {
    let (sha, message) = if svc.last_head.as_deref() == Some(push.before.as_str()) {
        (push.after.clone(), push.message.clone().unwrap_or_default())
    } else {
        let head = state.git.head(&push.repo, &push.branch).await?;
        (head.sha, head.message)
    };
    if sha.is_empty() || svc.last_head.as_deref() == Some(sha.as_str()) {
        return Ok(());
    }
    let wanted = !deployments::skip_ci(&message) && watched(state, svc, &sha).await;
    let message = Some(message.as_str()).filter(|m| !m.is_empty());
    let seen = Seen {
        sha: &sha,
        message,
        wanted,
    };
    Ok(heads::consider(state, svc, &seen).await?)
}

// When GitHub can't say, a push that may matter deploys.
async fn watched(state: &AppState, svc: &Service, sha: &str) -> bool {
    let patterns = svc.settings.watch_patterns();
    let Some(last) = svc.last_head.as_deref() else {
        return true;
    };
    if patterns.is_empty() || svc.auto_deploy_paused_at.is_some() {
        return true;
    }
    let Some((repo, _)) = svc.settings.source.branch() else {
        return true;
    };
    match state.git.changed_files(repo, last, sha).await {
        Ok(Some(files)) => {
            let watched = service::watches(&patterns, &files);
            if !watched {
                tracing::info!(
                    service = %svc.id,
                    sha,
                    "a push changed no file the service watches: it doesn't deploy"
                );
            }
            watched
        }
        Ok(None) => true,
        Err(err) => {
            tracing::warn!(
                service = %svc.id,
                error = report(&err),
                "read the files a push changed"
            );
            true
        }
    }
}
