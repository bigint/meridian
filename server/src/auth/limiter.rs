//! A sliding-window rate limit per key: sign-ins per client address, from
//! all strangers together and per known device, current passwords per
//! session, and deploys per client address.

use std::collections::{HashMap, VecDeque};
use std::sync::Mutex;
use std::time::{Duration, Instant};

/// Allows at most `limit` events per key in any `window`.
#[derive(Debug)]
pub struct Limiter {
    limit: usize,
    window: Duration,
    // A plain mutex: each call holds it for a few map operations and never
    // across an await.
    events: Mutex<HashMap<String, VecDeque<Instant>>>,
}

impl Limiter {
    pub fn new(limit: usize, window: Duration) -> Self {
        Self {
            limit,
            window,
            events: Mutex::new(HashMap::new()),
        }
    }

    /// Records an event for `key` and says whether it is within the limit.
    /// A refused event is not recorded, so a client that keeps trying is let
    /// in again once its window has passed.
    pub fn allow(&self, key: &str) -> bool {
        let now = Instant::now();
        let Ok(mut events) = self.events.lock() else {
            // A panic elsewhere poisoned the map; refusing is the safe answer.
            return false;
        };
        let fresh = |t: &Instant| now.duration_since(*t) < self.window;
        // Forget keys with nothing recent, so the map can't grow without
        // bound.
        events.retain(|k, times| k == key || times.back().is_some_and(fresh));

        let times = events.entry(key.to_owned()).or_default();
        while times.front().is_some_and(|t| !fresh(t)) {
            times.pop_front();
        }
        if times.len() >= self.limit {
            return false;
        }
        times.push_back(now);
        true
    }
}
