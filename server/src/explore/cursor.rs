//! Cursors: a row's place in the order pages are read in, as an opaque
//! string the explorer hands back for the next page.

use base64::Engine as _;
use base64::engine::general_purpose::URL_SAFE_NO_PAD as B64;

use super::compile::MAX_LIMIT;
use crate::api::model::{QueryError, QueryErrorCode};

/// The most rows identical to a cursor's that earlier pages may have
/// returned. A page reads its limit and this many more, so a crafted cursor
/// can't make it read tens of thousands of rows; rows identical to the
/// nanosecond and in every column don't come in such numbers.
const MAX_DUP: u16 = MAX_LIMIT;

/// Rows are read newest first, and rows with the same timestamp by a hash of
/// their contents. `dup` is how many rows with exactly this timestamp and
/// hash the pages so far returned, so rows identical in every column are
/// each returned once.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Cursor {
    /// Unix nanoseconds.
    pub ts: i64,
    pub hash: u64,
    pub dup: u16,
}

impl Cursor {
    /// The cursor as the explorer sees it: 18 bytes, big-endian, in base64.
    pub fn encode(self) -> String {
        let mut b = [0u8; 18];
        b[..8].copy_from_slice(&self.ts.to_be_bytes());
        b[8..16].copy_from_slice(&self.hash.to_be_bytes());
        b[16..].copy_from_slice(&self.dup.to_be_bytes());
        B64.encode(b)
    }

    /// Reads a cursor [`Cursor::encode`] wrote, sent as `name`: exactly its
    /// 18 bytes, with a count of 1 to [`MAX_DUP`].
    pub fn decode(name: &str, s: &str) -> Result<Self, QueryError> {
        let bad = || {
            QueryError::new(
                QueryErrorCode::Page,
                format!("{name} isn't a cursor from an earlier page"),
            )
        };
        let b: [u8; 18] = B64
            .decode(s)
            .ok()
            .and_then(|b| b.try_into().ok())
            .ok_or_else(bad)?;
        let dup = u16::from_be_bytes([b[16], b[17]]);
        if !(1..=MAX_DUP).contains(&dup) {
            return Err(bad());
        }
        let word = |at: usize| {
            let mut w = [0u8; 8];
            w.copy_from_slice(&b[at..at + 8]);
            w
        };
        Ok(Self {
            ts: i64::from_be_bytes(word(0)),
            hash: u64::from_be_bytes(word(8)),
            dup,
        })
    }
}
