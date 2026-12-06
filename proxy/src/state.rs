//! The proxy's state on disk, in the volume meridian-node mounts: the
//! services it routes, and its part in the mesh (the remote routes, the
//! peers and the node's region), so a restarted proxy serves what it served
//! before.
//!
//! Each file is written atomically ([`write_atomic`]), so a crash leaves
//! either the old file or the new one.

use std::io;
use std::path::{Path, PathBuf};

use meridian_proto::fs::write_atomic;
use meridian_proto::proxy::Mesh;
use serde::Serialize;
use serde::de::DeserializeOwned;

use crate::service::Service;

const SERVICES: &str = "/var/lib/meridian-proxy/state.json";
const MESH: &str = "/var/lib/meridian-proxy/mesh.json";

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

/// The services saved; none when the file doesn't exist.
pub async fn load_services() -> Result<Vec<Service>, StateError> {
    load(Path::new(SERVICES)).await
}

/// Saves `services`.
pub async fn save_services(services: &[Service]) -> Result<(), StateError> {
    save(Path::new(SERVICES), &services).await
}

/// The mesh saved; an empty one when the file doesn't exist.
pub async fn load_mesh() -> Result<Mesh, StateError> {
    load(Path::new(MESH)).await
}

/// Saves `mesh`.
pub async fn save_mesh(mesh: &Mesh) -> Result<(), StateError> {
    save(Path::new(MESH), mesh).await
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
