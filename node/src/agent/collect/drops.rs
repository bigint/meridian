//! Rows dropped in the last hour, counted per minute.

use time::OffsetDateTime;

/// The buckets: one per minute of the hour.
const SLOTS: usize = 60;
const MINUTES: i64 = 60;

#[derive(Debug, Clone, Copy, Default)]
struct Bucket {
    minute: i64,
    rows: u64,
}

#[derive(Debug)]
pub struct Drops {
    buckets: [Bucket; SLOTS],
}

impl Default for Drops {
    fn default() -> Self {
        Self {
            buckets: [Bucket::default(); SLOTS],
        }
    }
}

impl Drops {
    pub fn count(&mut self, rows: u64) {
        if rows == 0 {
            return;
        }
        let minute = now_minute();
        let bucket = &mut self.buckets[slot(minute)];
        if bucket.minute != minute {
            *bucket = Bucket { minute, rows: 0 };
        }
        bucket.rows = bucket.rows.saturating_add(rows);
    }

    pub fn last_hour(&self) -> u64 {
        let minute = now_minute();
        self.buckets
            .iter()
            .filter(|bucket| minute - bucket.minute < MINUTES)
            .map(|bucket| bucket.rows)
            .sum()
    }
}

fn now_minute() -> i64 {
    OffsetDateTime::now_utc().unix_timestamp().div_euclid(60)
}

fn slot(minute: i64) -> usize {
    // rem_euclid by 60 is in 0..60.
    usize::try_from(minute.rem_euclid(MINUTES)).unwrap_or(0)
}
