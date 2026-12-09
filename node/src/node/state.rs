use std::collections::BTreeMap;
use std::fs::{DirBuilder, File, OpenOptions, TryLockError};
use std::io::{self, Read as _, Seek as _, Write as _};
use std::net::IpAddr;
use std::os::unix::fs::{DirBuilderExt as _, OpenOptionsExt as _};
use std::path::{Path, PathBuf};
use uuid::Uuid;

use meridian_proto::fs::write_atomic;
use meridian_proto::node::{Desired, UnitReport, UnitStatus};
use meridian_proto::proxy::Mesh;
use meridian_proto::runtime::report;
use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};
use time::OffsetDateTime;

use super::tunnel::Running;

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
    #[error("lock {}", path.display())]
    Lock { path: PathBuf, source: io::Error },
    #[error("another meridian-node ({holder}) holds {}", path.display())]
    Locked { path: PathBuf, holder: String },
    #[error("state file worker stopped")]
    Join(#[from] tokio::task::JoinError),
}

#[derive(Debug, Default, Serialize, Deserialize)]
pub struct State {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub server: Option<Uuid>,
    #[serde(default)]
    pub units: BTreeMap<String, UnitRecord>,
    #[serde(default)]
    pub unsent: BTreeMap<String, UnitReport>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub proxy: Option<String>,
    #[serde(default)]
    pub proxy_sent: bool,
    // Noted before they stop, so none stays out of the tunnel if the upgrade fails midway.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub paused: Vec<String>,
    // Cloudflare would send this node requests it can't serve.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub held: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub connectors: Vec<Running>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub exporting: BTreeMap<Uuid, Uuid>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub restored: BTreeMap<Uuid, Uuid>,
}

#[derive(Debug, Serialize, Deserialize)]
pub struct Offline {
    #[serde(default)]
    pub subnet: Option<String>,
    pub routes: BTreeMap<String, Vec<String>>,
    pub proxy_peers: Vec<IpAddr>,
    #[serde(default)]
    pub region: Option<String>,
    pub internal: BTreeMap<Uuid, BTreeMap<String, Vec<IpAddr>>>,
    pub private: BTreeMap<Uuid, Private>,
    /// Every server's private address.
    #[serde(default)]
    pub servers: Vec<IpAddr>,
    /// Every other node's containers' subnet.
    #[serde(default)]
    pub subnets: Vec<String>,
}

#[derive(Debug, Serialize, Deserialize)]
pub struct Private {
    pub project: Uuid,
    pub name: String,
}

impl Offline {
    pub fn mesh(&self) -> Mesh {
        Mesh {
            routes: self.routes.clone().into_iter().collect(),
            peers: self.proxy_peers.clone(),
            region: self.region.clone(),
        }
    }
}

impl From<&Desired> for Offline {
    fn from(desired: &Desired) -> Self {
        Self {
            subnet: desired.subnet.clone(),
            routes: desired.routes.clone(),
            proxy_peers: desired.proxy_peers.clone(),
            region: desired.region.clone(),
            internal: desired.internal.clone(),
            servers: desired.servers.clone(),
            subnets: desired.subnets.clone(),
            private: desired
                .units
                .iter()
                .filter(|unit| !unit.private_domain.is_empty())
                .map(|unit| {
                    let private = Private {
                        project: unit.project,
                        name: unit.private_domain.clone(),
                    };
                    (unit.service, private)
                })
                .collect(),
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct UnitRecord {
    pub service: Uuid,
    pub deployment: Uuid,
    pub app: String,
    pub fingerprint: String,
    #[serde(flatten)]
    pub outcome: Outcome,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub address: Option<String>,
    // Removed once a later image replaces it, so a failed deployment's image doesn't linger.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub image: Option<String>,
}

#[derive(Debug, Clone, Copy, Serialize, Deserialize)]
#[serde(tag = "status", rename_all = "lowercase")]
pub enum Outcome {
    Succeeded,
    Failed {
        #[serde(with = "time::serde::rfc3339")]
        at: OffsetDateTime,
    },
}

impl Outcome {
    pub fn status(self) -> UnitStatus {
        match self {
            Self::Succeeded => UnitStatus::Succeeded,
            Self::Failed { .. } => UnitStatus::Failed,
        }
    }
}

#[derive(Debug)]
pub struct Store {
    path: PathBuf,
    saved: Vec<u8>,
}

impl Store {
    pub async fn load<T: Default + DeserializeOwned>(
        path: PathBuf,
    ) -> Result<(Self, T), StateError> {
        let saved = match tokio::fs::read(&path).await {
            Ok(saved) => saved,
            Err(err) if err.kind() == io::ErrorKind::NotFound => Vec::new(),
            Err(source) => return Err(StateError::Read { path, source }),
        };
        let state = if saved.is_empty() {
            T::default()
        } else {
            serde_json::from_slice(&saved).map_err(|source| StateError::Parse {
                path: path.clone(),
                source,
            })?
        };
        Ok((Self { path, saved }, state))
    }

    // Only a cache: one that can't be read or parsed is treated as absent.
    pub async fn load_disposable<T: Default + DeserializeOwned>(path: PathBuf) -> (Self, T) {
        match Self::load(path.clone()).await {
            Ok(loaded) => loaded,
            Err(err) => {
                tracing::warn!("starting without it: {}", report(&err));
                (
                    Self {
                        path,
                        saved: Vec::new(),
                    },
                    T::default(),
                )
            }
        }
    }

    pub async fn save(&mut self, state: &impl Serialize) -> Result<(), StateError> {
        let data = serde_json::to_vec_pretty(state)?;
        if data == self.saved {
            return Ok(());
        }
        let path = self.path.clone();
        let written = data.clone();
        tokio::task::spawn_blocking(move || {
            write_atomic(&path, &written).map_err(|source| StateError::Write { path, source })
        })
        .await??;
        self.saved = data;
        Ok(())
    }
}

pub fn beside(state_path: &Path, suffix: &str) -> PathBuf {
    let mut path = state_path.as_os_str().to_owned();
    path.push(suffix);
    PathBuf::from(path)
}

fn parent(path: &Path) -> &Path {
    match path.parent() {
        Some(dir) if !dir.as_os_str().is_empty() => dir,
        _ => Path::new("."),
    }
}

// The kernel drops the lock when the process dies, so a crash leaves no stale lock.
#[derive(Debug)]
pub struct Lock {
    _file: File,
}

impl Lock {
    pub async fn take(state_path: &Path, holder: String) -> Result<Self, StateError> {
        let path = beside(state_path, ".lock");
        tokio::task::spawn_blocking(move || Self::take_blocking(path, &holder)).await?
    }

    fn take_blocking(path: PathBuf, holder: &str) -> Result<Self, StateError> {
        let lock = |source| StateError::Lock {
            path: path.clone(),
            source,
        };
        DirBuilder::new()
            .recursive(true)
            .mode(0o700)
            .create(parent(&path))
            .map_err(lock)?;
        let mut file = OpenOptions::new()
            .read(true)
            .write(true)
            .create(true)
            .truncate(false)
            .mode(0o600)
            .open(&path)
            .map_err(lock)?;
        match file.try_lock() {
            Ok(()) => {}
            Err(TryLockError::WouldBlock) => {
                let mut holder = String::new();
                // Only for the message: an unreadable holder still holds the lock.
                let _ = file.read_to_string(&mut holder);
                return Err(StateError::Locked {
                    path,
                    holder: holder.trim().to_owned(),
                });
            }
            Err(TryLockError::Error(source)) => return Err(lock(source)),
        }
        file.set_len(0).map_err(lock)?;
        file.rewind().map_err(lock)?;
        writeln!(file, "{holder}").map_err(lock)?;
        Ok(Self { _file: file })
    }
}
