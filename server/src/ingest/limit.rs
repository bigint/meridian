//! How many snapshots a sender may post: a count per key in fixed windows,
//! the first request starting a window. A fleet token is one secret on many
//! machines, so it is counted per machine and also in all.

use std::collections::HashMap;
use std::sync::{Mutex, PoisonError};
use std::time::Duration;

use tokio::time::Instant;

/// The limits' window, and the `Retry-After` a sender past one is told.
pub const WINDOW: Duration = Duration::from_mins(1);
/// Snapshots one token, or one machine on a fleet token, may send in a
/// window.
pub const PER_SENDER: u32 = 120;
/// Snapshots a fleet token may send in a window in all: 3,000 servers at
/// the default 15 seconds.
pub const FLEET_CEILING: u32 = 12_000;

/// Counts by key.
#[derive(Debug)]
pub struct Windows {
    // A plain mutex: each request holds it for a few map operations and
    // never across an await.
    state: Mutex<State>,
}

#[derive(Debug)]
struct State {
    counts: HashMap<String, Window>,
    swept: Instant,
}

#[derive(Clone, Copy, Debug)]
struct Window {
    start: Instant,
    count: u32,
}

impl Default for Windows {
    fn default() -> Self {
        Self {
            state: Mutex::new(State {
                counts: HashMap::new(),
                swept: Instant::now(),
            }),
        }
    }
}

impl Windows {
    /// Counts a request against every `(key, limit)` in `limits` and says
    /// whether it is within all of them. A request refused by any limit is
    /// counted against none, so one sender past its own limit never uses up
    /// a budget it shares with others.
    pub fn allow(&self, limits: &[(&str, u32)]) -> bool {
        let now = Instant::now();
        let mut state = self.state.lock().unwrap_or_else(PoisonError::into_inner);
        if now - state.swept > WINDOW {
            state.counts.retain(|_, w| now - w.start < WINDOW);
            state.swept = now;
        }
        let used = |state: &State, key: &str| {
            state
                .counts
                .get(key)
                .filter(|w| now - w.start < WINDOW)
                .map_or(0, |w| w.count)
        };
        if limits
            .iter()
            .any(|&(key, limit)| used(&state, key) >= limit)
        {
            return false;
        }
        for &(key, _) in limits {
            let window = state.counts.entry(key.to_owned()).or_insert(Window {
                start: now,
                count: 0,
            });
            if now - window.start >= WINDOW {
                *window = Window {
                    start: now,
                    count: 0,
                };
            }
            window.count += 1;
        }
        true
    }
}
