//! Images: pulling them, the id a reference resolves to, the ones nothing
//! uses, and removing one nothing uses.

use std::collections::HashSet;

use bollard::auth::DockerCredentials;
use bollard::query_parameters::{
    CreateImageOptions, InspectImageOptions, ListContainersOptions, ListImagesOptions,
    RemoveImageOptions,
};
use futures_util::StreamExt as _;
use meridian_proto::node::{PULL_TIMEOUT, RegistryAuth};
use tokio_util::sync::CancellationToken;

use super::{DockerError, Engine, api, short, status};

/// An image reference split into its parts, `repo:tag@digest`, at the
/// last `:` after the last `/`.
#[derive(Debug)]
pub struct ImageRef<'a> {
    pub repo: &'a str,
    /// `latest` when the reference names none.
    pub tag: &'a str,
    pub digest: Option<&'a str>,
}

impl<'a> ImageRef<'a> {
    pub fn parse(reference: &'a str) -> Self {
        let (rest, digest) = match reference.split_once('@') {
            Some((rest, digest)) => (rest, Some(digest)),
            None => (reference, None),
        };
        let slash = rest.rfind('/').map_or(0, |at| at + 1);
        let (repo, tag) = match rest[slash..].rfind(':') {
            Some(colon) => (&rest[..slash + colon], &rest[slash + colon + 1..]),
            None => (rest, "latest"),
        };
        Self { repo, tag, digest }
    }

    /// What to pull and run: by digest when there is one, as a tag can be
    /// moved by anyone who can push to the registry.
    pub fn pinned(&self) -> String {
        match self.digest {
            Some(digest) => format!("{}@{digest}", self.repo),
            None => format!("{}:{}", self.repo, self.tag),
        }
    }
}

impl Engine {
    /// Pulls `reference` within [`PULL_TIMEOUT`], unless `shutdown` comes
    /// first, reading Docker's progress to its end: the first error in it
    /// fails the pull. A reference by digest that is already here isn't
    /// pulled: a digest names one content only, and Docker would still ask
    /// the registry, so a rollback or a redeploy would need it up. `auth`
    /// signs in to a private registry; the Engine API never reads the
    /// host's own `docker login`.
    pub async fn pull(
        &self,
        reference: &str,
        auth: Option<&RegistryAuth>,
        shutdown: &CancellationToken,
    ) -> Result<(), DockerError> {
        let action = || format!("pull {reference}");
        let image = ImageRef::parse(reference);
        if image.digest.is_some() && self.has_image(reference).await? {
            return Ok(());
        }
        let options = CreateImageOptions {
            from_image: Some(image.repo.to_owned()),
            // Docker takes a digest in place of the tag.
            tag: Some(image.digest.unwrap_or(image.tag).to_owned()),
            ..Default::default()
        };
        let credentials = auth.map(|auth| DockerCredentials {
            username: Some(auth.username.clone()),
            password: Some(auth.password.clone()),
            ..Default::default()
        });
        let pulling = async {
            let mut progress = self.docker.create_image(Some(options), None, credentials);
            while let Some(step) = progress.next().await {
                step.map_err(|err| api(action(), err))?;
            }
            Ok(())
        };
        match shutdown
            .run_until_cancelled(tokio::time::timeout(PULL_TIMEOUT, pulling))
            .await
        {
            None => Err(DockerError::Cancelled { action: action() }),
            Some(Err(_)) => Err(DockerError::TimedOut {
                action: action(),
                after: PULL_TIMEOUT,
            }),
            Some(Ok(pulled)) => pulled,
        }
    }

    /// Whether image `reference` is here.
    async fn has_image(&self, reference: &str) -> Result<bool, DockerError> {
        match self
            .docker
            .inspect_image(reference, None::<InspectImageOptions>)
            .await
        {
            Ok(_) => Ok(true),
            Err(err) if status(&err) == Some(404) => Ok(false),
            Err(err) => Err(api(format!("inspect image {reference}"), err)),
        }
    }

    /// The id of the local image `reference`.
    pub async fn image_id(&self, reference: &str) -> Result<String, DockerError> {
        let image = self
            .docker
            .inspect_image(reference, None::<InspectImageOptions>)
            .await
            .map_err(|err| api(format!("inspect image {reference}"), err))?;
        Ok(image.id.unwrap_or_default())
    }

    /// The ids of the images no tag names and no container uses, stopped
    /// ones included.
    pub async fn unused_untagged(&self) -> Result<Vec<String>, DockerError> {
        let options = ListContainersOptions {
            all: true,
            ..Default::default()
        };
        let used: HashSet<String> = self
            .docker
            .list_containers(Some(options))
            .await
            .map_err(|err| api("list containers", err))?
            .into_iter()
            .filter_map(|container| container.image_id)
            .collect();
        let images = self
            .docker
            .list_images(None::<ListImagesOptions>)
            .await
            .map_err(|err| api("list images", err))?;
        Ok(images
            .into_iter()
            // Older Engines list an untagged image as `<none>:<none>`.
            .filter(|image| image.repo_tags.iter().all(|tag| tag == "<none>:<none>"))
            .filter(|image| !used.contains(&image.id))
            .map(|image| image.id)
            .collect())
    }

    /// Removes image `id`, or the reference it names, unless a container,
    /// stopped ones included, still uses it or another tag still names it;
    /// a missing one is fine.
    pub async fn remove_image(&self, id: &str) -> Result<(), DockerError> {
        match self
            .docker
            .remove_image(id, None::<RemoveImageOptions>, None)
            .await
        {
            Ok(_) => Ok(()),
            Err(err) if matches!(status(&err), Some(404 | 409)) => Ok(()),
            Err(err) => {
                let shown = id.strip_prefix("sha256:").map_or(id, short);
                Err(api(format!("remove image {shown}"), err))
            }
        }
    }
}
