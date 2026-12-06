//! Noticing pushes: every repository service's branch head, read each
//! minute, answered as a push when it moved; and every image service's
//! tag, pinned to the digest it names each minute, answered as a push when
//! that changed.
//!
//! The two are polled apart, [`poll_repos`] and [`poll_images`], each on
//! its own schedule: a registry that is down never holds up a push to a
//! repository. Image services are read a few at once, each read bounded
//! (see `registry::pin`), so one slow registry doesn't hold up the rest.

use std::time::Duration;

use futures_util::StreamExt as _;
use futures_util::stream;
use meridian_proto::runtime::report;

use crate::api::AppState;
use crate::deployments::{self, DeployError, Kind, Request};
use crate::githost::GitError;
use crate::registry::{self, RegistryError};
use crate::service::{self, CredentialsError, Service, SourceKind};
use crate::store;

/// How often each branch head, and each image's tag, is polled.
pub const POLL_INTERVAL: Duration = Duration::from_mins(1);
/// How many image services' registries are read at once.
const IMAGE_POLLS: usize = 8;

#[derive(Debug, thiserror::Error)]
enum PollError {
    #[error(transparent)]
    Git(#[from] GitError),
    #[error(transparent)]
    Registry(#[from] RegistryError),
    #[error("poll")]
    Credentials(#[from] CredentialsError),
    #[error("poll")]
    Store(#[from] sqlx::Error),
    #[error("poll")]
    Deploy(#[from] DeployError),
}

/// Reads the branch head of every repository service with auto-deploy on,
/// and answers it as a push when it moved. A paused service only records
/// it, for when auto-deploy is turned back on. A service that can't be read
/// is logged and skipped; the rest go on.
pub async fn poll_repos(state: &AppState) -> Result<(), sqlx::Error> {
    for svc in service::auto_deploying(state.store.read()).await? {
        if svc.settings.source.kind == SourceKind::Image {
            continue;
        }
        if let Err(err) = poll_repo(state, &svc).await {
            tracing::warn!(service = %svc.id, error = report(&err), "poll for pushes");
        }
    }
    Ok(())
}

/// [`poll_repos`] for image services: reads the digest each one's tag
/// names, [`IMAGE_POLLS`] at once.
pub async fn poll_images(state: &AppState) -> Result<(), sqlx::Error> {
    let services = service::auto_deploying(state.store.read()).await?;
    stream::iter(
        services
            .iter()
            .filter(|svc| svc.settings.source.kind == SourceKind::Image),
    )
    .for_each_concurrent(IMAGE_POLLS, |svc| async move {
        if let Err(err) = poll_image(state, svc).await {
            tracing::warn!(
                service = %svc.id,
                error = report(&err),
                "poll an image's tag"
            );
        }
    })
    .await;
    Ok(())
}

async fn poll_repo(state: &AppState, svc: &Service) -> Result<(), PollError> {
    let Some((repo, branch)) = svc.settings.source.branch() else {
        return Ok(());
    };
    let head = state.git.head(repo, branch).await?;
    if head.sha.is_empty() || svc.last_head.as_deref() == Some(head.sha.as_str()) {
        return Ok(());
    }
    let wanted = !deployments::skip_ci(&head.message) && watched(state, svc, &head.sha).await;
    let seen = Seen {
        head: &head.sha,
        sha: Some(&head.sha),
        message: Some(&head.message),
        image: None,
        wanted,
    };
    consider(state, svc, &seen).await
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

/// An image service's tag, pinned to the digest it names now. An image by
/// digest never moves, so it is never asked about.
async fn poll_image(state: &AppState, svc: &Service) -> Result<(), PollError> {
    let Some(image) = svc.settings.source.image() else {
        return Ok(());
    };
    if image.contains('@') {
        return Ok(());
    }
    let auth =
        service::credentials(state.store.read(), state.vault.as_ref(), svc.id, image).await?;
    let pinned = registry::pin(&state.http, image, auth.as_ref()).await?;
    if svc.last_head.as_deref() == Some(pinned.as_str()) {
        return Ok(());
    }
    let seen = Seen {
        head: &pinned,
        sha: None,
        message: None,
        image: Some(&pinned),
        wanted: true,
    };
    consider(state, svc, &seen).await
}

/// What a poll saw of a service's source move to.
struct Seen<'a> {
    /// What becomes the service's last head: the commit, or the image
    /// pinned.
    head: &'a str,
    /// The commit, for a repository service.
    sha: Option<&'a str>,
    message: Option<&'a str>,
    /// The image pinned, for an image service.
    image: Option<&'a str>,
    /// Whether it deploys with auto-deploy on: not a commit that asks to
    /// skip, or that changes no file the service watches.
    wanted: bool,
}

/// One service's answer to a new head. The head is always recorded; it
/// deploys only with auto-deploy on and not paused, when it is wanted. The
/// service is read again in the write transaction: GitHub or the registry
/// took a while to answer, and meanwhile a rollback may have paused
/// auto-deploy, or the source moved to another branch or image, whose head
/// this isn't. When the last head moved meanwhile, someone else read the
/// head after this poll did, maybe a newer one: the next poll compares
/// with theirs, rather than this one recording an older head over it.
async fn consider(state: &AppState, polled: &Service, seen: &Seen<'_>) -> Result<(), PollError> {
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
        // recorded, so the next push tries again, not every poll. Nothing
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
