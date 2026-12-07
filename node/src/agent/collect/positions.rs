use std::collections::HashMap;
use std::fs;
use std::io::{self, Read as _};
use std::path::Path;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use meridian_proto::fs::write_atomic;
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;
use tokio_util::sync::CancellationToken;

use crate::agent::containers::is_container_id;

const FILE: &str = "/var/lib/meridian-node/ship.json";
const SAVE_EVERY: Duration = Duration::from_secs(2);
const MAX_FILE: u64 = 16 << 20;

#[derive(Debug, Clone)]
pub struct Positions {
    /// A mutex: the follower reads while the shipper moves them; never held across an await.
    state: Arc<Mutex<State>>,
}

#[derive(Debug, Default)]
struct State {
    stamps: HashMap<String, OffsetDateTime>,
    dirty: bool,
    warned: bool,
}

impl Positions {
    pub async fn load() -> Self {
        let read = tokio::task::spawn_blocking(|| read_file(Path::new(FILE)))
            .await
            .unwrap_or_else(|err| Err(io::Error::other(err)));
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
                        path = FILE,
                        error = %err,
                        "shipped positions are not valid JSON; starting without them"
                    );
                    HashMap::new()
                }
            },
            Ok(None) => HashMap::new(),
            Err(err) => {
                tracing::warn!(
                    path = FILE,
                    error = %err,
                    "cannot read the shipped positions; starting without them"
                );
                HashMap::new()
            }
        };
        Self {
            state: Arc::new(Mutex::new(State {
                stamps,
                ..State::default()
            })),
        }
    }

    fn lock(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub fn get(&self, id: &str) -> Option<OffsetDateTime> {
        self.lock().stamps.get(id).copied()
    }

    pub fn advance(&self, id: &str, at: OffsetDateTime) {
        let mut state = self.lock();
        if state.stamps.get(id).is_some_and(|current| at <= *current) {
            return;
        }
        state.stamps.insert(id.to_owned(), at);
        state.dirty = true;
    }

    pub fn forget(&self, ids: &[String]) {
        let mut state = self.lock();
        for id in ids {
            if state.stamps.remove(id).is_some() {
                state.dirty = true;
            }
        }
    }

    pub fn containers(&self) -> Vec<String> {
        self.lock().stamps.keys().cloned().collect()
    }

    /// The last save is the caller's, once nothing can move a position.
    pub async fn run(self, shutdown: CancellationToken) {
        let mut ticker = tokio::time::interval(SAVE_EVERY);
        loop {
            tokio::select! {
                () = shutdown.cancelled() => return,
                _ = ticker.tick() => self.save().await,
            }
        }
    }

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
        let written = match document {
            Ok(document) => {
                tokio::task::spawn_blocking(move || write_atomic(Path::new(FILE), &document))
                    .await
                    .unwrap_or_else(|err| Err(io::Error::other(err)))
            }
            Err(err) => Err(io::Error::other(err)),
        };
        let mut state = self.lock();
        match written {
            Ok(()) => {
                if state.warned {
                    tracing::info!(path = FILE, "shipped positions saved again");
                    state.warned = false;
                }
            }
            Err(err) => {
                // Tried again at the next save.
                state.dirty = true;
                if !state.warned {
                    tracing::warn!(
                        path = FILE,
                        error = report(&err),
                        "cannot save the shipped positions; a restart will re-read logs from where they were last saved"
                    );
                    state.warned = true;
                }
            }
        }
    }
}

#[derive(serde::Serialize, serde::Deserialize)]
struct Saved<K: Eq + std::hash::Hash> {
    #[serde(default)]
    containers: HashMap<K, String>,
}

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
