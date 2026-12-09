use std::io;
use std::path::{Path, PathBuf};

use meridian_proto::fs::write_atomic;
use meridian_proto::proxy::Peering;
use serde::Serialize;
use serde::de::DeserializeOwned;

use crate::service::Service;

const SERVICES: &str = "/var/lib/meridian-proxy/state.json";
const PEERING: &str = "/var/lib/meridian-proxy/peering.json";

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

pub async fn load_services() -> Result<Vec<Service>, StateError> {
    load(Path::new(SERVICES)).await
}

pub async fn save_services(services: &[Service]) -> Result<(), StateError> {
    save(Path::new(SERVICES), &services).await
}

pub async fn load_peering() -> Result<Peering, StateError> {
    load(Path::new(PEERING)).await
}

pub async fn save_peering(peering: &Peering) -> Result<(), StateError> {
    save(Path::new(PEERING), peering).await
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
