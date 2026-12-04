//! The shipped positions: per followed container, the stamp of the last log
//! line Meridian took, so a restart resumes after it.
//!
//! They are kept in memory and saved to `<MERIDIAN_STATE_DIR>/ship.json`
//! (`{"containers": {<id>: <RFC 3339 stamp>}}`, the Go agent's file, so an
//! upgraded server resumes where it was) at most every two seconds,
//! atomically: a temp file, synced, renamed over the old one. A state dir
//! that can't be written costs a warning; positions are then kept only
//! until the agent restarts.

use std::collections::HashMap;
use std::fs;
use std::io::{self, Read as _, Write as _};
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;
use tokio_util::sync::CancellationToken;

use crate::containers::is_container_id;
use crate::report::report;

const FILE: &str = "ship.json";
/// What a temp file beside it starts with.
const TEMP_PREFIX: &str = ".ship.json.";
const SAVE_EVERY: Duration = Duration::from_secs(2);
const MAX_FILE: u64 = 16 << 20;

/// The positions. Cheap to clone; every clone shares them.
#[derive(Debug, Clone)]
pub struct Positions {
    path: Arc<PathBuf>,
    /// A mutex, because the follower reads positions where it decides where
    /// a stream starts while the shipper moves them as batches land; never
    /// held across an await.
    state: Arc<Mutex<State>>,
}

#[derive(Debug, Default)]
struct State {
    stamps: HashMap<String, OffsetDateTime>,
    dirty: bool,
    /// A failed save has been logged; the next success is too.
    warned: bool,
}

impl Positions {
    /// Reads the saved positions. A missing or unreadable file is an empty
    /// set: followers then start where they would for a new container.
    pub async fn load(dir: &Path) -> Self {
        let path = dir.join(FILE);
        let read = {
            let path = path.clone();
            let dir = dir.to_owned();
            tokio::task::spawn_blocking(move || {
                remove_temps(&dir);
                read_file(&path)
            })
            .await
            .unwrap_or_else(|err| Err(io::Error::other(err)))
        };
        let stamps = match read {
            Ok(Some(text)) => match serde_json::from_str::<Saved<String>>(&text) {
                Ok(saved) => saved
                    .containers
                    .into_iter()
                    .filter(|(id, _)| is_container_id(id))
                    .filter_map(|(id, stamp)| {
                        OffsetDateTime::parse(&stamp, &Rfc3339)
                            .ok()
                            .map(|at| (id, at))
                    })
                    .collect(),
                Err(err) => {
                    tracing::warn!(
                        path = %path.display(),
                        error = %err,
                        "shipped positions are not valid JSON; starting without them"
                    );
                    HashMap::new()
                }
            },
            Ok(None) => HashMap::new(),
            Err(err) => {
                tracing::warn!(
                    path = %path.display(),
                    error = %err,
                    "cannot read the shipped positions; starting without them"
                );
                HashMap::new()
            }
        };
        Self {
            path: Arc::new(path),
            state: Arc::new(Mutex::new(State {
                stamps,
                ..State::default()
            })),
        }
    }

    fn lock(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Container `id`'s last shipped stamp.
    pub fn get(&self, id: &str) -> Option<OffsetDateTime> {
        self.lock().stamps.get(id).copied()
    }

    /// Moves `id`'s position to `at`, never backwards.
    pub fn advance(&self, id: &str, at: OffsetDateTime) {
        let mut state = self.lock();
        if state.stamps.get(id).is_some_and(|current| at <= *current) {
            return;
        }
        state.stamps.insert(id.to_owned(), at);
        state.dirty = true;
    }

    /// Drops the positions of containers gone for good.
    pub fn forget(&self, ids: &[String]) {
        let mut state = self.lock();
        for id in ids {
            if state.stamps.remove(id).is_some() {
                state.dirty = true;
            }
        }
    }

    /// Every container with a position.
    pub fn containers(&self) -> Vec<String> {
        self.lock().stamps.keys().cloned().collect()
    }

    /// Saves what changed every two seconds until `shutdown`. The last save
    /// is the caller's, once nothing can move a position any more.
    pub async fn run(self, shutdown: CancellationToken) {
        let mut ticker = tokio::time::interval(SAVE_EVERY);
        loop {
            tokio::select! {
                () = shutdown.cancelled() => return,
                _ = ticker.tick() => self.save().await,
            }
        }
    }

    /// Writes the file now if anything changed.
    pub async fn save(&self) {
        let document = {
            let mut state = self.lock();
            if !state.dirty {
                return;
            }
            state.dirty = false;
            let containers = state
                .stamps
                .iter()
                .filter_map(|(id, at)| Some((id.as_str(), at.format(&Rfc3339).ok()?)))
                .collect();
            serde_json::to_vec(&Saved::<&str> { containers })
        };
        let path = Arc::clone(&self.path);
        let written = match document {
            Ok(document) => tokio::task::spawn_blocking(move || write_atomic(&path, &document))
                .await
                .unwrap_or_else(|err| Err(io::Error::other(err))),
            Err(err) => Err(io::Error::other(err)),
        };
        let mut state = self.lock();
        match written {
            Ok(()) => {
                if state.warned {
                    tracing::info!(path = %self.path.display(), "shipped positions saved again");
                    state.warned = false;
                }
            }
            Err(err) => {
                // Tried again at the next save.
                state.dirty = true;
                if !state.warned {
                    tracing::warn!(
                        path = %self.path.display(),
                        error = report(&err),
                        "cannot save the shipped positions; a restart will re-read logs from where they were last saved"
                    );
                    state.warned = true;
                }
            }
        }
    }
}

/// The file: per container id, the stamp of its last line taken.
#[derive(serde::Serialize, serde::Deserialize)]
struct Saved<K: Eq + std::hash::Hash> {
    #[serde(default)]
    containers: HashMap<K, String>,
}

/// The file's text; none when there is no file.
fn read_file(path: &Path) -> io::Result<Option<String>> {
    let file = match fs::File::open(path) {
        Ok(file) => file,
        Err(err) if err.kind() == io::ErrorKind::NotFound => return Ok(None),
        Err(err) => return Err(err),
    };
    let mut text = String::new();
    file.take(MAX_FILE + 1).read_to_string(&mut text)?;
    if text.len() as u64 > MAX_FILE {
        return Err(io::Error::other(format!("larger than {MAX_FILE} bytes")));
    }
    Ok(Some(text))
}

/// Writes `data` to a temp file beside `path` and renames it over `path`,
/// so a crash leaves either the old file or the new one.
fn write_atomic(path: &Path, data: &[u8]) -> io::Result<()> {
    let dir = path.parent().unwrap_or_else(|| Path::new("."));
    let temp = dir.join(format!("{TEMP_PREFIX}{}", std::process::id()));
    let written = (|| {
        let mut file = fs::File::create(&temp)?;
        file.write_all(data)?;
        file.sync_all()?;
        fs::rename(&temp, path)
    })();
    if written.is_err() {
        let _ = fs::remove_file(&temp);
        return written;
    }
    // The rename lives in the directory: sync it too, or a power cut can
    // undo it. Not every filesystem lets a directory sync.
    if let Ok(dir) = fs::File::open(dir) {
        let _ = dir.sync_all();
    }
    Ok(())
}

/// Deletes the temp files a crash in the middle of a save left behind.
fn remove_temps(dir: &Path) {
    let Ok(entries) = fs::read_dir(dir) else {
        return;
    };
    for entry in entries.flatten() {
        if entry.file_name().to_string_lossy().starts_with(TEMP_PREFIX) {
            let _ = fs::remove_file(entry.path());
        }
    }
}
