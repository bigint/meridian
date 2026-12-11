use std::collections::HashMap;
use std::io;
use std::path::Path;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::Duration;

use meridian_proto::fs::write_atomic;
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio_util::sync::CancellationToken;

const FILE: &str = "/var/lib/meridian-node/ship.json";
const SAVE_EVERY: Duration = Duration::from_secs(2);

#[derive(Debug, Clone)]
pub struct Positions {
    /// A mutex: the follower reads while the shipper moves them; never held across an await.
    state: Arc<Mutex<State>>,
}

#[derive(Debug, Default)]
struct State {
    stamps: HashMap<String, Stamp>,
    dirty: bool,
    warned: bool,
}

impl Positions {
    pub async fn load() -> Self {
        let stamps = match tokio::fs::read(FILE).await {
            Ok(text) => match serde_json::from_slice(&text) {
                Ok(stamps) => stamps,
                Err(err) => {
                    tracing::warn!(
                        path = FILE,
                        error = %err,
                        "shipped positions are not valid JSON; starting without them"
                    );
                    HashMap::new()
                }
            },
            Err(err) if err.kind() == io::ErrorKind::NotFound => HashMap::new(),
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
        self.lock().stamps.get(id).map(|stamp| stamp.0)
    }

    pub fn advance(&self, id: &str, at: OffsetDateTime) {
        let mut state = self.lock();
        if state.stamps.get(id).is_some_and(|current| at <= current.0) {
            return;
        }
        state.stamps.insert(id.to_owned(), Stamp(at));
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
            serde_json::to_vec(&state.stamps)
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

/// Saved as RFC 3339.
#[derive(Debug, Clone, Copy, serde::Serialize, serde::Deserialize)]
struct Stamp(#[serde(with = "time::serde::rfc3339")] OffsetDateTime);
