//! Noticing image services' new images: every image service's tag, pinned
//! to the digest it names each minute, answered as a push when that
//! changed. Image services are read a few at once, each read bounded (see
//! `registry::pin`), so one slow registry doesn't hold up the rest.
//! Repositories aren't polled: GitHub sends their pushes (see `push`).

use std::time::Duration;

use futures_util::StreamExt as _;
use futures_util::stream;
use meridian_proto::runtime::report;

use super::heads::{self, HeadError, Seen};
use crate::api::AppState;
use crate::registry::{self, RegistryError};
use crate::service::{self, CredentialsError, Service, SourceKind};

/// How often each image's tag is polled.
pub const POLL_INTERVAL: Duration = Duration::from_mins(1);
/// How many image services' registries are read at once.
const IMAGE_POLLS: usize = 8;

#[derive(Debug, thiserror::Error)]
enum PollError {
    #[error(transparent)]
    Registry(#[from] RegistryError),
    #[error("poll")]
    Credentials(#[from] CredentialsError),
    #[error("poll")]
    Head(#[from] HeadError),
}

/// Reads the digest each image service with auto-deploy on has its tag
/// name, [`IMAGE_POLLS`] at once, and answers it as a push when it moved. A
/// paused service only records it, for when auto-deploy is turned back on.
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
    Ok(heads::consider(state, svc, &seen).await?)
}
