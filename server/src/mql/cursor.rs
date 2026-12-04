//! Cursors: a row's place in the order pages are read in, as an opaque
//! string the explorer hands back for the next page.

use base64::Engine as _;
use base64::alphabet::URL_SAFE;
use base64::engine::DecodePaddingMode;
use base64::engine::general_purpose::{GeneralPurpose, GeneralPurposeConfig};

use super::{Code, Error};

/// URL-safe base64 without padding. Decoding forgives stray low bits in the
/// last character, as cursors have always been read.
const B64: GeneralPurpose = GeneralPurpose::new(
    &URL_SAFE,
    GeneralPurposeConfig::new()
        .with_encode_padding(false)
        .with_decode_padding_mode(DecodePaddingMode::RequireNone)
        .with_decode_allow_trailing_bits(true),
);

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

    /// Reads a cursor [`Cursor::encode`] wrote, sent as `name`. One without
    /// a count (16 bytes) stands for its one row.
    pub fn decode(name: &str, s: &str) -> Result<Self, Error> {
        let bad = || {
            Error::request(
                Code::Page,
                format!("{name} isn't a cursor from an earlier page"),
            )
        };
        let b = B64.decode(s).map_err(|_| bad())?;
        let dup = match b.len() {
            16 => 1,
            18 => u16::from_be_bytes([b[16], b[17]]),
            _ => return Err(bad()),
        };
        // The length is checked: both words are there.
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
