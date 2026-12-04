//! GitHub's answers kept for their `ETag`s. A GET that sends a kept ETag as
//! `If-None-Match` and hears 304 costs nothing against the rate limit, which
//! matters for a poll that reads every branch head each minute.

use std::collections::HashMap;

use bytes::Bytes;

/// What the cache holds in all, in bytes.
const LIMIT: usize = 16 << 20;
/// The largest one answer kept, in bytes.
pub const ENTRY_LIMIT: usize = 1 << 20;

/// A 200 answer kept for its ETag.
#[derive(Clone, Debug)]
pub struct Answer {
    pub etag: String,
    /// The `Link` header, for the next page of a listing.
    pub link: Option<String>,
    pub body: Bytes,
}

impl Answer {
    fn size(&self) -> usize {
        self.etag.len() + self.link.as_ref().map_or(0, String::len) + self.body.len()
    }
}

/// Answers by URL, bounded by the bytes they hold, the least recently used
/// out first. It holds a few hundred entries at most, so finding the oldest
/// by a scan is cheaper than keeping an order.
#[derive(Debug, Default)]
pub struct Cache {
    entries: HashMap<String, Entry>,
    size: usize,
    clock: u64,
}

#[derive(Debug)]
struct Entry {
    answer: Answer,
    size: usize,
    used: u64,
}

impl Cache {
    /// The answer kept for `key`, now the most recently used.
    pub fn get(&mut self, key: &str) -> Option<Answer> {
        self.clock += 1;
        let entry = self.entries.get_mut(key)?;
        entry.used = self.clock;
        Some(entry.answer.clone())
    }

    /// Keeps `answer` under `key`, dropping the least recently used until it
    /// fits. An answer over [`ENTRY_LIMIT`] is not kept, and replaces
    /// nothing.
    pub fn put(&mut self, key: String, answer: Answer) {
        let size = key.len() + answer.size();
        if size > ENTRY_LIMIT {
            return;
        }
        if let Some(old) = self.entries.remove(&key) {
            self.size -= old.size;
        }
        while self.size + size > LIMIT {
            let Some(oldest) = self
                .entries
                .iter()
                .min_by_key(|(_, e)| e.used)
                .map(|(k, _)| k.clone())
            else {
                break;
            };
            if let Some(gone) = self.entries.remove(&oldest) {
                self.size -= gone.size;
            }
        }
        self.clock += 1;
        self.size += size;
        self.entries.insert(
            key,
            Entry {
                answer,
                size,
                used: self.clock,
            },
        );
    }
}
