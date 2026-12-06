//! What `meridian-node` remembers across passes and restarts, and the lock
//! that keeps it to one `meridian-node` per state file.
//!
//! The state file is JSON, written atomically, so a crash leaves either the
//! old file or the new one. It holds no secrets. Beside it, what the node
//! needs to keep serving while Meridian can't be reached, [`Offline`], is
//! kept the same way, in a file only its owner can read.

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

/// The node's memory.
#[derive(Debug, Default, Serialize, Deserialize)]
pub struct State {
    /// The server Meridian last sent a desired state for: a new one, when
    /// this one was deleted and joined again, is told every unit and the
    /// proxy's listener afresh.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub server: Option<Uuid>,
    /// The revision of the last desired state applied in full, sent back
    /// as the ETag.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub revision: Option<String>,
    /// The last outcome of each unit on this host, by key.
    #[serde(default)]
    pub units: BTreeMap<String, UnitRecord>,
    /// Each unit's newest status Meridian hasn't taken yet, by key: sent
    /// again until it is.
    #[serde(default)]
    pub unsent: BTreeMap<String, UnitReport>,
    /// This node's proxy peer listener, sent with every report.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub proxy: Option<String>,
    /// Whether Meridian has [`State::proxy`].
    #[serde(default)]
    pub proxy_sent: bool,
    /// The tunnel connectors a proxy upgrade stopped, by id, to start again
    /// once a proxy answers: noted before they stop, so none stays out of
    /// the tunnel when the upgrade fails or meridian-node stops halfway.
    /// Meridian's word on the tunnel replaces them.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub paused: Vec<String>,
    /// The tunnel connectors stopped while this node held units and ran
    /// none of them, by id, to start again once one runs: Cloudflare would
    /// send such a node requests it has nothing to serve with.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub held: Vec<String>,
    /// This node's tunnel connectors that run, as the last look found
    /// them, so the next look reads the log only of one started since.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub connectors: Vec<Running>,
    /// The services moving off this node with their volumes, with the
    /// deployment that moves each: their containers are kept stopped. One
    /// no longer moving runs here again if it is still wanted here.
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub exporting: BTreeMap<Uuid, Uuid>,
    /// The services moving here whose volume was made from the old node's
    /// data, with the deployment that moves each, so it is made only once.
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub restored: BTreeMap<Uuid, Uuid>,
}

/// What this server keeps serving while Meridian can't be reached, after a
/// restart or a reboot too, from the last desired state it fetched: the
/// node's subnet, the proxy's remote routes and peers, and the private names
/// the private DNS answers. The units' containers keep running on their own,
/// and those the host or Docker stopped are started again.
#[derive(Debug, Serialize, Deserialize)]
pub struct Offline {
    #[serde(default)]
    pub subnet: Option<String>,
    pub routes: BTreeMap<String, Vec<String>>,
    pub proxy_peers: Vec<IpAddr>,
    /// The node's region, its hop in each request's `X-Meridian-Trace`.
    #[serde(default)]
    pub region: Option<String>,
    pub internal: BTreeMap<Uuid, BTreeMap<String, Vec<IpAddr>>>,
    /// The private name of each service this node runs a unit of, with its
    /// project, by service.
    pub private: BTreeMap<Uuid, Private>,
}

/// A service's private name and the project it is answered in.
#[derive(Debug, Serialize, Deserialize)]
pub struct Private {
    pub project: Uuid,
    pub name: String,
}

impl Offline {
    /// What the proxy is told of the mesh.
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

/// How the last apply of one unit went.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct UnitRecord {
    pub service: Uuid,
    pub deployment: Uuid,
    /// `svc-<service>`: what is removed when the unit is.
    pub app: String,
    pub fingerprint: String,
    #[serde(flatten)]
    pub outcome: Outcome,
    /// Why it failed, as it was reported; empty when it didn't.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
    /// The address of the container that served it when it was last
    /// reported; empty when none did.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub address: Option<String>,
    /// The image the last apply ran, as it was pulled. Once a later
    /// deployment's image takes its place it is removed, unless a container
    /// still uses it, so a failed deployment's image doesn't stay for good.
    /// Empty when unknown.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub image: Option<String>,
}

#[derive(Debug, Clone, Copy, Serialize, Deserialize)]
#[serde(tag = "status", rename_all = "lowercase")]
pub enum Outcome {
    Succeeded,
    /// It is tried again a while after `at`.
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

/// Where a state file lives, and what was last written there, so an
/// unchanged state is not written again.
#[derive(Debug)]
pub struct Store {
    path: PathBuf,
    saved: Vec<u8>,
}

impl Store {
    /// The state saved at `path`; the default when there is none.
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

    /// Like [`Store::load`], for a file that is only a cache: one that
    /// can't be read or no longer parses (say, after an upgrade changed
    /// its shape) is logged and treated as absent, so it never stops
    /// `meridian-node` from starting. The next save overwrites it.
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

    /// Writes `state` when it differs from what was last written.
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

/// `<state_path><suffix>`: a file kept beside the state file.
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

/// An exclusive lock on `<state>.lock`, held as long as this value lives:
/// two `meridian-node`s on one state file would deploy over each other. The
/// kernel drops it when the process dies, so a crash leaves no stale lock.
/// The file names its holder, for the error the next one gets.
#[derive(Debug)]
pub struct Lock {
    _file: File,
}

impl Lock {
    /// Takes the lock beside `state_path` for `holder`, or fails naming
    /// whoever has it.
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
                // Only for the message: an unreadable holder is still held.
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
