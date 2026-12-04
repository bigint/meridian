//! What `meridian-node` remembers across passes and restarts, and the lock
//! that keeps it to one `meridian-node` per state file.
//!
//! The state file is JSON, written atomically: to a `.tmp` beside it (mode
//! 0600), synced, renamed over the old one, and the directory synced, so a
//! crash leaves either the old file or the new one. It holds no secrets.

use std::collections::BTreeMap;
use std::fs::{self, DirBuilder, File, OpenOptions, TryLockError};
use std::io::{self, Read as _, Seek as _, Write as _};
use std::os::unix::fs::{DirBuilderExt as _, OpenOptionsExt as _};
use std::path::{Path, PathBuf};

use meridian_proto::node::{UnitReport, UnitStatus};
use serde::{Deserialize, Serialize};
use time::OffsetDateTime;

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
#[derive(Debug, Default, Clone, PartialEq, Serialize, Deserialize)]
pub struct State {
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
    /// This node's proxy mesh listener, sent with every report.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub proxy: String,
    /// Whether Meridian has [`State::meridian-proxy`].
    #[serde(default)]
    pub proxy_sent: bool,
}

/// How the last apply of one unit went.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct UnitRecord {
    pub service: i64,
    pub deployment: i64,
    /// `svc-<service>`: what is removed when the unit is.
    pub app: String,
    pub fingerprint: String,
    #[serde(flatten)]
    pub outcome: Outcome,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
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

/// Where the state lives, and what was last written there, so an unchanged
/// state is not written again.
#[derive(Debug)]
pub struct Store {
    path: PathBuf,
    saved: Vec<u8>,
}

impl Store {
    /// The state saved at `path`; empty when there is none.
    pub async fn load(path: PathBuf) -> Result<(Self, State), StateError> {
        let saved = match tokio::fs::read(&path).await {
            Ok(saved) => saved,
            Err(err) if err.kind() == io::ErrorKind::NotFound => Vec::new(),
            Err(source) => return Err(StateError::Read { path, source }),
        };
        let state = if saved.is_empty() {
            State::default()
        } else {
            serde_json::from_slice(&saved).map_err(|source| StateError::Parse {
                path: path.clone(),
                source,
            })?
        };
        Ok((Self { path, saved }, state))
    }

    /// Writes `state` when it differs from what was last written.
    pub async fn save(&mut self, state: &State) -> Result<(), StateError> {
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

fn write_atomic(path: &Path, data: &[u8]) -> io::Result<()> {
    let dir = parent(path);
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
        let mut path = state_path.as_os_str().to_owned();
        path.push(".lock");
        let path = PathBuf::from(path);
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
