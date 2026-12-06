//! A build's source: the commit's tarball as GitHub serves it, streamed
//! through Meridian and unpacked as it arrives. Nothing in it may land
//! outside the checkout: an entry that would, by `..`, an absolute path, a
//! link pointing out or a path through a symlink, stops the build. Every
//! write also goes through a capability handle on the checkout, so a case
//! the checks miss still can't leave it. Reads are the other half: Railpack
//! follows links when it reads the checkout, so once it is unpacked every
//! symlink is resolved for real and one that lands outside stops the build.

use std::collections::HashSet;
use std::io::{self, Read};
use std::path::{Component, Path, PathBuf};
use uuid::Uuid;

use cap_std::ambient_authority;
use cap_std::fs::{Dir, OpenOptions, OpenOptionsExt as _};
use flate2::read::GzDecoder;
use futures_util::{StreamExt as _, TryStreamExt as _};
use tar::{Archive, EntryType};
use tokio_util::io::{StreamReader, SyncIoBridge};
use tokio_util::sync::CancellationToken;

use super::api::{Api, ApiError};
use super::path::inside;

/// The most a repository may unpack to, so a hostile archive can't fill the
/// builder's disk.
const MAX_UNPACKED: u64 = 4 << 30;

/// The source didn't arrive or didn't unpack.
#[derive(Debug, thiserror::Error)]
pub enum SourceError {
    #[error(transparent)]
    Api(#[from] ApiError),
    #[error("source")]
    Read(#[source] io::Error),
    #[error("source: {0:?} leaves the repository")]
    Leaves(PathBuf),
    #[error("source: the repository unpacks to more than {} GiB", MAX_UNPACKED >> 30)]
    TooLarge,
    #[error("source: writing {}", .0.display())]
    Write(PathBuf, #[source] io::Error),
    #[error("source: unpacking stopped")]
    Task(#[source] tokio::task::JoinError),
    #[error("cancelled")]
    Cancelled,
}

/// Fetches build `id`'s source and unpacks it into `dir`, which it makes.
pub(super) async fn fetch(
    api: &Api,
    id: Uuid,
    dir: &Path,
    cancel: &CancellationToken,
) -> Result<(), SourceError> {
    let response = tokio::select! {
        response = api.source(id) => response?,
        () = cancel.cancelled() => return Err(SourceError::Cancelled),
    };
    // A cancel ends the body early, which ends the unpacking with an error.
    let body = response
        .bytes_stream()
        .map_err(io::Error::other)
        .take_until(cancel.clone().cancelled_owned());
    let reader = SyncIoBridge::new(StreamReader::new(Box::pin(body)));
    let dir = dir.to_owned();
    let unpacked = tokio::task::spawn_blocking(move || unpack(reader, &dir))
        .await
        .map_err(SourceError::Task)?;
    if cancel.is_cancelled() {
        return Err(SourceError::Cancelled);
    }
    unpacked
}

/// Unpacks a gzipped tarball of a repository into `dir`, dropping the first
/// element of every path (GitHub's `<owner>-<repo>-<sha>/`).
fn unpack(reader: impl Read, dir: &Path) -> Result<(), SourceError> {
    let write = |path: &Path| {
        let path = path.to_owned();
        move |err| SourceError::Write(path, err)
    };
    std::fs::create_dir_all(dir).map_err(write(dir))?;
    let root = Dir::open_ambient_dir(dir, ambient_authority()).map_err(write(dir))?;
    let mut archive = Archive::new(GzDecoder::new(reader));
    // Entries made as symlinks, by path: nothing may be written through one.
    let mut symlinks = HashSet::new();
    let mut left = MAX_UNPACKED;
    for entry in archive.entries().map_err(SourceError::Read)? {
        let mut entry = entry.map_err(SourceError::Read)?;
        let raw = entry.path().map_err(SourceError::Read)?.into_owned();
        let Some(name) = strip(&raw, &symlinks)? else {
            continue;
        };
        if let Some(parent) = name
            .parent()
            .filter(|parent| !parent.as_os_str().is_empty())
        {
            root.create_dir_all(parent).map_err(write(&name))?;
        }
        match entry.header().entry_type() {
            EntryType::Directory => root.create_dir_all(&name).map_err(write(&name))?,
            EntryType::Regular => {
                // Keep the executable bit; drop setuid and the like.
                let mode = entry.header().mode().map_err(SourceError::Read)? & 0o755 | 0o600;
                let mut file = root
                    .open_with(
                        &name,
                        OpenOptions::new()
                            .write(true)
                            .create(true)
                            .truncate(true)
                            .mode(mode),
                    )
                    .map_err(write(&name))?;
                let copied =
                    io::copy(&mut (&mut entry).take(left + 1), &mut file).map_err(write(&name))?;
                left = left.checked_sub(copied).ok_or(SourceError::TooLarge)?;
            }
            EntryType::Symlink => {
                let target = link_name(&entry)?;
                let parent = name.parent().unwrap_or(Path::new(""));
                if target.has_root() || inside(parent, &target).is_none() {
                    return Err(SourceError::Leaves(raw));
                }
                root.symlink(&target, &name).map_err(write(&name))?;
                symlinks.insert(name);
            }
            EntryType::Link => {
                let target = link_name(&entry)?;
                let Some(target) = strip(&target, &symlinks)? else {
                    return Err(SourceError::Leaves(raw));
                };
                // A hard link to a symlink copies the link text to a new
                // folder, where it may point somewhere else entirely.
                if symlinks.contains(&target) {
                    return Err(SourceError::Leaves(raw));
                }
                root.hard_link(&target, &root, &name)
                    .map_err(write(&name))?;
            }
            // Devices, FIFOs and GitHub's pax comment headers have no place
            // in a build context.
            _ => {}
        }
    }
    resolve_links(dir, &symlinks)
}

/// Resolves every symlink the archive made and stops the build if one lands
/// outside `dir`. The checks while unpacking read each link's text alone; a
/// chain of links, each harmless on its own, can still climb out. A link to
/// nothing is left alone: there is nothing outside for it to reach.
fn resolve_links(dir: &Path, symlinks: &HashSet<PathBuf>) -> Result<(), SourceError> {
    let root = std::fs::canonicalize(dir).map_err(|err| SourceError::Write(dir.to_owned(), err))?;
    for link in symlinks {
        match std::fs::canonicalize(dir.join(link)) {
            Ok(resolved) if resolved.starts_with(&root) => {}
            Ok(_) => return Err(SourceError::Leaves(link.clone())),
            Err(err) if err.kind() == io::ErrorKind::NotFound => {}
            Err(err) => return Err(SourceError::Write(link.clone(), err)),
        }
    }
    Ok(())
}

fn link_name<R: Read>(entry: &tar::Entry<'_, R>) -> Result<PathBuf, SourceError> {
    entry
        .link_name()
        .map_err(SourceError::Read)?
        .map(std::borrow::Cow::into_owned)
        .ok_or_else(|| SourceError::Read(io::Error::other("a link without a target")))
}

/// `name` without its first element, checked to stay inside the repository
/// without passing through a symlink; `None` for the top directory itself.
fn strip(name: &Path, symlinks: &HashSet<PathBuf>) -> Result<Option<PathBuf>, SourceError> {
    let leaves = || SourceError::Leaves(name.to_owned());
    let mut components = name.components();
    match components.next() {
        None => return Ok(None),
        Some(Component::Normal(_) | Component::CurDir) => {}
        Some(_) => return Err(leaves()),
    }
    let rest = inside(Path::new(""), components.as_path()).ok_or_else(leaves)?;
    if rest.as_os_str().is_empty() {
        return Ok(None);
    }
    if rest
        .ancestors()
        .skip(1)
        .any(|parent| symlinks.contains(parent))
    {
        return Err(leaves());
    }
    Ok(Some(rest))
}
