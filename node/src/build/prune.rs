//! Deleting a tag frees no disk; the registry's garbage collector, on a timer, does that.

use std::time::Duration;

use meridian_proto::build::{MAX_PRUNE_BATCH, MAX_PRUNE_REPOSITORIES, PruneRequest, Pruned};
use meridian_proto::runtime::report;

use super::api::{Api, ApiError};
use super::registry::{Registry, RegistryError};

pub(super) const PRUNE_EVERY: Duration = Duration::from_mins(10);
pub(super) const PRUNE_FIRST: Duration = Duration::from_mins(1);
const MAX_ROUNDS: usize = 20;

#[derive(Debug, thiserror::Error)]
pub enum PruneError {
    #[error("asking Meridian what to prune")]
    Api(#[from] ApiError),
    #[error("listing the registry")]
    Registry(#[from] RegistryError),
}

pub(super) async fn prune(api: &Api, registry: &Registry) -> Result<(), PruneError> {
    let mut repositories = registry.repositories(MAX_PRUNE_REPOSITORIES).await?;
    let (mut images, mut tags) = (0, 0);
    for _ in 0..MAX_ROUNDS {
        // Only the first request sends the repositories: gone services don't change between batches.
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
        // A short batch was the last; one where nothing went would come back the same.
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
