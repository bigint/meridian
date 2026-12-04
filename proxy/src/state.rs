//! The proxy's state on disk: the services it routes, and the remote routes, so
//! a restarted proxy serves what it served before.
//!
//! Each file is written atomically: to a `.tmp` beside it (mode 0600), then
//! synced, renamed over the old one, and the directory synced, so a crash
//! leaves either the old file or the new one.

use std::fs::{self, DirBuilder, File, OpenOptions};
use std::io::{self, Write as _};
use std::os::unix::fs::{DirBuilderExt as _, OpenOptionsExt as _};
use std::path::{Path, PathBuf};

use serde::Serialize;
use serde::de::DeserializeOwned;

use crate::remote::Routes;
use crate::service::Service;

#[derive(Debug, thiserror::Error)]
pub enum StateError {
    #[error("read {}", path.display())]
    Read { path: PathBuf, source: io::Error },
    #[error("parse {}", path.display())]
    Parse {
        path: PathBuf,
        source: serde_json::Error,
    },
    #[error("write {}", path.display())]
    Write { path: PathBuf, source: io::Error },
    #[error("encode state")]
    Encode(#[from] serde_json::Error),
    #[error("state writer stopped")]
    Join(#[from] tokio::task::JoinError),
}

/// The services saved at `path`; none when the file doesn't exist.
pub async fn load_services(path: &Path) -> Result<Vec<Service>, StateError> {
    load(path).await
}

/// Saves `services` to `path`.
pub async fn save_services(path: &Path, services: &[Service]) -> Result<(), StateError> {
    save(path, &services).await
}

/// The remote routes saved at `path`; none when the file doesn't exist.
pub async fn load_remote(path: &Path) -> Result<Routes, StateError> {
    load(path).await
}

/// Saves `routes` to `path`.
pub async fn save_remote(path: &Path, routes: &Routes) -> Result<(), StateError> {
    save(path, routes).await
}

async fn load<T: DeserializeOwned + Default>(path: &Path) -> Result<T, StateError> {
    let data = match tokio::fs::read(path).await {
        Ok(data) => data,
        Err(err) if err.kind() == io::ErrorKind::NotFound => return Ok(T::default()),
        Err(source) => {
            return Err(StateError::Read {
                path: path.to_owned(),
                source,
            });
        }
    };
    serde_json::from_slice(&data).map_err(|source| StateError::Parse {
        path: path.to_owned(),
        source,
    })
}

async fn save<T: Serialize + ?Sized>(path: &Path, value: &T) -> Result<(), StateError> {
    let data = serde_json::to_vec_pretty(value)?;
    let path = path.to_owned();
    tokio::task::spawn_blocking(move || {
        write_atomic(&path, &data).map_err(|source| StateError::Write { path, source })
    })
    .await?
}

fn write_atomic(path: &Path, data: &[u8]) -> io::Result<()> {
    let dir = match path.parent() {
        Some(dir) if !dir.as_os_str().is_empty() => dir,
        _ => Path::new("."),
    };
    DirBuilder::new().recursive(true).mode(0o700).create(dir)?;

    let mut tmp = path.as_os_str().to_owned();
    tmp.push(".tmp");
    let tmp = PathBuf::from(tmp);
    let written = (|| {
        let mut file = OpenOptions::new()
            .write(true)
            .create(true)
            .truncate(true)
            .mode(0o600)
            .open(&tmp)?;
        file.write_all(data)?;
        file.sync_all()?;
        fs::rename(&tmp, path)
    })();
    if written.is_err() {
        // Best effort: the error that matters is the one being returned.
        let _ = fs::remove_file(&tmp);
    }
    written?;
    File::open(dir)?.sync_all()
}
