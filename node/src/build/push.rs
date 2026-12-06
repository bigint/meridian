//! Pushes a build's image from the OCI layout BuildKit exported into the
//! build's directory to the builder's registry. BuildKit itself can't: its
//! network, where the build's own code runs, is kept off the builder and the
//! tailnet.
//!
//! Only `index.json` and blobs named `blobs/sha256/<64 hex>` are read, each
//! a regular file; the registry checks every blob and manifest against its
//! digest. The push holds the registry's lock, shared, so its garbage
//! collector, which takes it alone, never deletes a blob this push found
//! already there or is uploading.

use std::collections::HashSet;
use std::fs::File;
use std::io;
use std::path::{Path, PathBuf};
use std::time::Duration;

use nix::errno::Errno;
use nix::fcntl::{Flock, FlockArg};
use serde::Deserialize;
use tokio_util::sync::CancellationToken;

use super::log::BuildLog;
use super::registry::{ImageRef, Registry, RegistryError, sha256_hex};

/// The most of `index.json` or a manifest read.
const MAX_MANIFEST_BYTES: u64 = 4 << 20;
/// How often a push waiting for the registry's lock tries again.
const LOCK_RETRY: Duration = Duration::from_secs(1);

/// An image index's media types, OCI's and Docker's.
const INDEX_TYPES: [&str; 2] = [
    "application/vnd.oci.image.index.v1+json",
    "application/vnd.docker.distribution.manifest.list.v2+json",
];
/// An image manifest's media types, OCI's and Docker's.
const MANIFEST_TYPES: [&str; 2] = [
    "application/vnd.oci.image.manifest.v1+json",
    "application/vnd.docker.distribution.manifest.v2+json",
];

/// The image couldn't be pushed.
#[derive(Debug, thiserror::Error)]
pub enum PushError {
    #[error(transparent)]
    Registry(#[from] RegistryError),
    #[error("reading the exported image: {path}")]
    Read {
        path: String,
        #[source]
        source: io::Error,
    },
    #[error("the exported image: {0}")]
    Layout(String),
    #[error("the exported image: {path}")]
    Decode {
        path: String,
        #[source]
        source: serde_json::Error,
    },
    #[error("the registry's lock {path}")]
    Lock {
        path: String,
        #[source]
        source: io::Error,
    },
    #[error("cancelled")]
    Cancelled,
}

/// What a descriptor in an index or a manifest says about a blob.
#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct Descriptor {
    #[serde(default)]
    media_type: String,
    digest: String,
    size: u64,
}

/// An index or a manifest, as far as a push needs it.
#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct Document {
    #[serde(default)]
    media_type: String,
    #[serde(default)]
    manifests: Vec<Descriptor>,
    config: Option<Descriptor>,
    #[serde(default)]
    layers: Vec<Descriptor>,
}

/// Pushes the image in the OCI layout `layout` as `image`, `host:port/
/// repository:tag`, to `registry` (`host:port`) when there is one, the
/// builder's own on its loopback, which nodes reach as `image`'s host
/// through Tailscale Serve, else to `image`'s host. Holds the registry's
/// lock at `lock` when there is one, and returns the image's digest: the
/// top manifest's, or its index's.
pub(super) async fn push(
    layout: &Path,
    image: &str,
    registry: Option<&str>,
    lock: Option<&Path>,
    log: &BuildLog,
    cancel: &CancellationToken,
) -> Result<String, PushError> {
    let target = ImageRef::parse(image)?;
    let registry = Registry::new(registry.unwrap_or(&target.registry), &super::user_agent())?;
    let index: Document = read_json(&layout.join("index.json")).await?;
    let [top] = index.manifests.as_slice() else {
        return Err(PushError::Layout(format!(
            "index.json lists {} images, not one",
            index.manifests.len()
        )));
    };

    let _held = match lock {
        Some(path) => Some(hold_lock(path, log, cancel).await?),
        None => None,
    };
    log.line(format_args!("Pushing {image}"));
    let mut push = Push {
        registry: &registry,
        layout,
        repository: &target.repository,
        log,
        done: HashSet::new(),
    };
    let pushed = async {
        if INDEX_TYPES.contains(&top.media_type.as_str()) {
            let (body, document) = push.read_manifest(top).await?;
            for child in &document.manifests {
                if !MANIFEST_TYPES.contains(&child.media_type.as_str()) {
                    return Err(PushError::Layout(format!(
                        "the index lists {} of type {:?}",
                        child.digest, child.media_type
                    )));
                }
                let (child_body, child_document) = push.read_manifest(child).await?;
                push.image(child, &child.digest, child_body, &child_document)
                    .await?;
            }
            push.manifest(top, &target.tag, body).await
        } else if MANIFEST_TYPES.contains(&top.media_type.as_str()) {
            let (body, document) = push.read_manifest(top).await?;
            push.image(top, &target.tag, body, &document).await
        } else {
            Err(PushError::Layout(format!(
                "index.json lists {} of type {:?}",
                top.digest, top.media_type
            )))
        }
    };
    tokio::select! {
        pushed = pushed => pushed?,
        () = cancel.cancelled() => return Err(PushError::Cancelled),
    }
    log.line(format_args!("Pushed {image}@{}", top.digest));
    Ok(top.digest.clone())
}

/// One push: the blobs it already put, or found there.
struct Push<'a> {
    registry: &'a Registry,
    layout: &'a Path,
    repository: &'a str,
    log: &'a BuildLog,
    done: HashSet<String>,
}

impl Push<'_> {
    /// An image manifest's config and layers, then the manifest itself
    /// under `reference`.
    async fn image(
        &mut self,
        manifest: &Descriptor,
        reference: &str,
        body: Vec<u8>,
        document: &Document,
    ) -> Result<(), PushError> {
        let config = document
            .config
            .as_ref()
            .ok_or_else(|| PushError::Layout(format!("{} has no config", manifest.digest)))?;
        for blob in std::iter::once(config).chain(&document.layers) {
            self.blob(blob).await?;
        }
        self.manifest(manifest, reference, body).await
    }

    /// Uploads a blob unless the registry has it, or this push put it.
    async fn blob(&mut self, blob: &Descriptor) -> Result<(), PushError> {
        if self.done.contains(&blob.digest) {
            return Ok(());
        }
        let path = blob_path(self.layout, blob).await?;
        if self
            .registry
            .has_blob(self.repository, &blob.digest)
            .await?
        {
            self.log
                .line(format_args!("  {} exists", short(&blob.digest)));
        } else {
            self.registry
                .upload_blob(self.repository, &blob.digest, &path, blob.size)
                .await?;
            self.log.line(format_args!(
                "  {} pushed, {}",
                short(&blob.digest),
                size(blob.size)
            ));
        }
        self.done.insert(blob.digest.clone());
        Ok(())
    }

    /// Puts a manifest's exact bytes under `reference`.
    async fn manifest(
        &mut self,
        manifest: &Descriptor,
        reference: &str,
        body: Vec<u8>,
    ) -> Result<(), PushError> {
        self.registry
            .put_manifest(
                self.repository,
                reference,
                &manifest.media_type,
                &manifest.digest,
                body,
            )
            .await?;
        Ok(())
    }

    /// The manifest or index `descriptor` names: its bytes, which must be
    /// as long as it says, and what they hold.
    async fn read_manifest(
        &self,
        descriptor: &Descriptor,
    ) -> Result<(Vec<u8>, Document), PushError> {
        if descriptor.size > MAX_MANIFEST_BYTES {
            return Err(PushError::Layout(format!(
                "{} is too large for a manifest",
                descriptor.digest
            )));
        }
        let path = blob_path(self.layout, descriptor).await?;
        let body = tokio::fs::read(&path)
            .await
            .map_err(|source| read_error(&path, source))?;
        let document: Document =
            serde_json::from_slice(&body).map_err(|source| PushError::Decode {
                path: path.display().to_string(),
                source,
            })?;
        // The registry stores it as the type its descriptor says.
        if !document.media_type.is_empty() && document.media_type != descriptor.media_type {
            return Err(PushError::Layout(format!(
                "{} says it is {:?}, its descriptor {:?}",
                descriptor.digest, document.media_type, descriptor.media_type
            )));
        }
        Ok((body, document))
    }
}

/// The file of blob `descriptor` in `layout`: a regular file, as long as
/// the descriptor says.
async fn blob_path(layout: &Path, descriptor: &Descriptor) -> Result<PathBuf, PushError> {
    let hex = sha256_hex(&descriptor.digest)?;
    let path = layout.join("blobs").join("sha256").join(hex);
    let meta = tokio::fs::symlink_metadata(&path)
        .await
        .map_err(|source| read_error(&path, source))?;
    if !meta.is_file() || meta.len() != descriptor.size {
        return Err(PushError::Layout(format!(
            "{} isn't a file of {} bytes",
            descriptor.digest, descriptor.size
        )));
    }
    Ok(path)
}

/// `index.json`, a regular file of at most [`MAX_MANIFEST_BYTES`].
async fn read_json(path: &Path) -> Result<Document, PushError> {
    let meta = tokio::fs::symlink_metadata(path)
        .await
        .map_err(|source| read_error(path, source))?;
    if !meta.is_file() || meta.len() > MAX_MANIFEST_BYTES {
        return Err(PushError::Layout(format!(
            "{} isn't a small file",
            path.display()
        )));
    }
    let body = tokio::fs::read(path)
        .await
        .map_err(|source| read_error(path, source))?;
    serde_json::from_slice(&body).map_err(|source| PushError::Decode {
        path: path.display().to_string(),
        source,
    })
}

fn read_error(path: &Path, source: io::Error) -> PushError {
    PushError::Read {
        path: path.display().to_string(),
        source,
    }
}

/// Takes the registry's lock at `path`, shared, waiting while the garbage
/// collector holds it. It is let go when dropped.
async fn hold_lock(
    path: &Path,
    log: &BuildLog,
    cancel: &CancellationToken,
) -> Result<Flock<File>, PushError> {
    let lock_error = |source| PushError::Lock {
        path: path.display().to_string(),
        source,
    };
    let mut file = File::open(path).map_err(lock_error)?;
    let mut waited = false;
    loop {
        // Never blocks: a lock the collector holds is tried again.
        match Flock::lock(file, FlockArg::LockSharedNonblock) {
            Ok(held) => return Ok(held),
            Err((back, Errno::EWOULDBLOCK)) => file = back,
            Err((_, errno)) => return Err(lock_error(io::Error::from(errno))),
        }
        if !waited {
            log.line("Waiting for the registry's cleanup to finish");
            waited = true;
        }
        tokio::select! {
            () = tokio::time::sleep(LOCK_RETRY) => {}
            () = cancel.cancelled() => return Err(PushError::Cancelled),
        }
    }
}

/// A digest's first 12 hex digits, as Docker shows a layer.
fn short(digest: &str) -> &str {
    let hex = digest.strip_prefix("sha256:").unwrap_or(digest);
    hex.get(..12).unwrap_or(hex)
}

/// A size in bytes, as people read it.
fn size(bytes: u64) -> String {
    const MB: u64 = 1 << 20;
    if bytes < MB {
        format!("{} kB", bytes.div_ceil(1024))
    } else {
        let tenths = bytes * 10 / MB;
        format!("{}.{} MB", tenths / 10, tenths % 10)
    }
}
