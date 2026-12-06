//! Cleaning the builder's registry up, between builds: Meridian says which
//! deployments' images may go, and which repositories belong to services
//! that are gone; the builder deletes their tags and says which are gone.
//! A tag that wasn't there is gone too. Deleting a tag frees no disk: the
//! registry's garbage collector, which the installer runs on a timer, does
//! that for every manifest no tag holds any more.

use std::time::Duration;

use meridian_proto::build::{MAX_PRUNE_BATCH, MAX_PRUNE_REPOSITORIES, PruneRequest, Pruned};
use meridian_proto::runtime::report;

use super::api::{Api, ApiError};
use super::registry::{Registry, RegistryError};

/// How often an idle builder cleans its registry up.
pub(super) const PRUNE_EVERY: Duration = Duration::from_mins(10);
/// How long after it starts an idle builder first does.
pub(super) const PRUNE_FIRST: Duration = Duration::from_mins(1);
/// The most batches one cleanup asks for: the rest waits for the next.
const MAX_ROUNDS: usize = 20;

/// A cleanup stopped.
#[derive(Debug, thiserror::Error)]
pub enum PruneError {
    #[error("asking Meridian what to prune")]
    Api(#[from] ApiError),
    #[error("listing the registry")]
    Registry(#[from] RegistryError),
}

/// Deletes every image Meridian lets go of, a batch at a time, and every
/// tag of a repository whose service is gone.
pub(super) async fn prune(api: &Api, registry: &Registry) -> Result<(), PruneError> {
    let mut repositories = registry.repositories(MAX_PRUNE_REPOSITORIES).await?;
    let (mut images, mut tags) = (0, 0);
    for _ in 0..MAX_ROUNDS {
        // The repositories go with the first request only: the services
        // that are gone don't change from one batch to the next.
        let request = PruneRequest {
            repositories: std::mem::take(&mut repositories),
        };
        let list = api.prune(&request).await?;
        for repository in &list.dead_repositories {
            tags += delete_repository(registry, repository).await;
        }
        let mut gone = Pruned::default();
        for image in &list.images {
            match registry.delete_tag(&image.repository, &image.tag).await {
                Ok(_) => gone.deployments.push(image.deployment),
                Err(err) => tracing::warn!(
                    "registry: deleting deployment {}'s image: {}",
                    image.deployment,
                    report(&err)
                ),
            }
        }
        if !gone.deployments.is_empty() {
            api.pruned(&gone).await?;
        }
        images += gone.deployments.len();
        // A short batch was the last; one where nothing went would come
        // back the same.
        if list.images.len() < MAX_PRUNE_BATCH || gone.deployments.is_empty() {
            break;
        }
    }
    if images > 0 || tags > 0 {
        tracing::info!(
            "registry: let go of {images} deployments' images and {tags} tags of removed services"
        );
    }
    Ok(())
}

/// Deletes every tag of `repository`, whose service is gone, and says how
/// many went.
async fn delete_repository(registry: &Registry, repository: &str) -> usize {
    let tags = match registry.tags(repository).await {
        Ok(tags) => tags,
        Err(err) => {
            tracing::warn!("registry: listing {repository}: {}", report(&err));
            return 0;
        }
    };
    let mut deleted = 0;
    for tag in &tags {
        match registry.delete_tag(repository, tag).await {
            Ok(true) => deleted += 1,
            Ok(false) => {}
            Err(err) => tracing::warn!("registry: deleting {repository}:{tag}: {}", report(&err)),
        }
    }
    deleted
}
