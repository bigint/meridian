//! A push GitHub sent: every repository service with auto-deploy on that
//! builds the pushed branch records the new head, and deploys it unless the
//! commit says `[skip ci]`, it changes no file the service's watch paths
//! name, or auto-deploy is paused.

use meridian_proto::runtime::report;

use super::heads::{self, HeadError, Seen};
use crate::api::AppState;
use crate::deployments;
use crate::githost::GitError;
use crate::service::{self, Service};

/// A push, as the webhook's delivery tells it.
#[derive(Clone, Debug)]
pub struct Push {
    /// `owner/name`.
    pub repo: String,
    pub branch: String,
    /// The branch's head before the push and after it.
    pub before: String,
    pub after: String,
    /// The new head's message.
    pub message: Option<String>,
}

#[derive(Debug, thiserror::Error)]
enum PushError {
    #[error(transparent)]
    Git(#[from] GitError),
    #[error("push")]
    Head(#[from] HeadError),
}

/// Answers `push` for every service it moves. A service that can't is
/// logged and skipped; the rest go on.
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

/// One service's answer to a push. When the push starts from the head the
/// service last saw, its new head is the push's. Otherwise a push came in
/// between, or came again, or this one is older than one already answered:
/// the branch's head now, asked of GitHub, is the one that counts.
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
        head: &sha,
        sha: Some(&sha),
        message,
        image: None,
        wanted,
    };
    Ok(heads::consider(state, svc, &seen).await?)
}

/// Whether the push from the service's last head to `sha` changed a file
/// its watch paths name. True when it has none, when there is no last
/// head to compare with, when it wouldn't deploy anyway, and when GitHub
/// can't say: a push that may matter deploys.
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
