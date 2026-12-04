//! Images: pulling them, and the id a reference resolves to.

use std::time::Duration;

use bollard::query_parameters::{CreateImageOptions, InspectImageOptions};
use futures_util::StreamExt as _;
use tokio_util::sync::CancellationToken;

use super::{DockerError, Engine, api};

/// How long a pull may take.
const PULL_TIMEOUT: Duration = Duration::from_mins(10);

/// An image reference split into its parts, `repo:tag@digest`, at the
/// last `:` after the last `/`.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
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
    /// fails the pull.
    pub async fn pull(
        &self,
        reference: &str,
        shutdown: &CancellationToken,
    ) -> Result<(), DockerError> {
        let action = || format!("pull {reference}");
        let image = ImageRef::parse(reference);
        let options = CreateImageOptions {
            from_image: Some(image.repo.to_owned()),
            // Docker takes a digest in place of the tag.
            tag: Some(image.digest.unwrap_or(image.tag).to_owned()),
            ..Default::default()
        };
        let pulling = async {
            let mut progress = self.docker.create_image(Some(options), None, None);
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

    /// The id of the local image `reference`.
    pub async fn image_id(&self, reference: &str) -> Result<String, DockerError> {
        let image = self
            .docker
            .inspect_image(reference, None::<InspectImageOptions>)
            .await
            .map_err(|err| api(format!("inspect image {reference}"), err))?;
        Ok(image.id.unwrap_or_default())
    }
}
