//! The proxy's state on disk: the services it routes, the remote routes,
//! the mesh's peers and the node's region, so a restarted proxy serves what
//! it served before.
//!
//! Each file is written atomically ([`write_atomic`]), so a crash leaves
//! either the old file or the new one.

use std::io;
use std::path::{Path, PathBuf};

use meridian_proto::fs::write_atomic;
use meridian_proto::proxy::Peers;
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

/// The mesh's peers saved at `path`; none when the file doesn't exist.
pub async fn load_peers(path: &Path) -> Result<Peers, StateError> {
    load(path).await
}

/// Saves `peers` to `path`.
pub async fn save_peers(path: &Path, peers: &Peers) -> Result<(), StateError> {
    save(path, peers).await
}

/// The region saved at `path`; empty when the file doesn't exist.
pub async fn load_region(path: &Path) -> Result<String, StateError> {
    load(path).await
}

/// Saves `region` to `path`.
pub async fn save_region(path: &Path, region: &str) -> Result<(), StateError> {
    save(path, region).await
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
