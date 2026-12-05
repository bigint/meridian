//! Each server's budget of telemetry bytes: a token bucket a node fills at
//! 5 MiB a second, up to one batch's worth, so one noisy node can't flood
//! ClickHouse.

use std::collections::HashMap;
use std::sync::{Mutex, PoisonError};
use std::time::{Duration, Instant};
use uuid::Uuid;

use meridian_proto::agent::telemetry::MAX_TELEMETRY_BYTES;

/// How many decompressed bytes a node may send a second.
const NODE_RATE: f64 = (5 << 20) as f64;
/// The most a bucket holds: one batch.
#[allow(clippy::cast_precision_loss, reason = "8 MiB is exact in an f64")]
const CAPACITY: f64 = MAX_TELEMETRY_BYTES as f64;
/// Past this many buckets, those idle a minute are forgotten.
const MANY: usize = 10_000;

#[derive(Debug)]
struct Bucket {
    tokens: f64,
    at: Instant,
}

/// The buckets by server. A lock, held for a moment per request: the
/// requests of one server share its bucket.
#[derive(Debug, Default)]
pub struct Budget {
    buckets: Mutex<HashMap<Uuid, Bucket>>,
}

impl Budget {
    /// Takes `bytes` from the server's budget, or says how long until there
    /// would be room.
    #[allow(clippy::cast_precision_loss, reason = "byte counts are at most 8 MiB")]
    pub fn take(&self, server: Uuid, bytes: usize) -> Result<(), Duration> {
        if bytes == 0 {
            return Ok(());
        }
        let now = Instant::now();
        let mut buckets = self.buckets.lock().unwrap_or_else(PoisonError::into_inner);
        if !buckets.contains_key(&server) && buckets.len() >= MANY {
            buckets.retain(|_, b| now.duration_since(b.at) <= Duration::from_mins(1));
        }
        let bucket = buckets.entry(server).or_insert(Bucket {
            tokens: CAPACITY,
            at: now,
        });
        bucket.tokens =
            (bucket.tokens + now.duration_since(bucket.at).as_secs_f64() * NODE_RATE).min(CAPACITY);
        bucket.at = now;
        let wanted = bytes as f64;
        if bucket.tokens < wanted {
            return Err(Duration::from_secs_f64(
                (wanted - bucket.tokens) / NODE_RATE,
            ));
        }
        bucket.tokens -= wanted;
        Ok(())
    }

    /// Returns `bytes` taken for a request that was refused for no fault
    /// of the sender's, such as ClickHouse not answering.
    #[allow(clippy::cast_precision_loss, reason = "byte counts are at most 8 MiB")]
    pub fn give_back(&self, server: Uuid, bytes: usize) {
        let mut buckets = self.buckets.lock().unwrap_or_else(PoisonError::into_inner);
        if let Some(bucket) = buckets.get_mut(&server) {
            bucket.tokens = (bucket.tokens + bytes as f64).min(CAPACITY);
        }
    }
}
