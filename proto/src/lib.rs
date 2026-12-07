pub mod access;
pub mod agent;
pub mod build;
pub mod container;
pub mod duration;
pub mod fs;
pub mod node;
pub mod proxy;
pub mod runtime;
pub mod tls;

use std::fmt::Write as _;

use aws_lc_rs::digest::{SHA256, digest};

pub fn sha256_hex(data: &[u8]) -> String {
    digest(&SHA256, data)
        .as_ref()
        .iter()
        .fold(String::with_capacity(64), |mut out, byte| {
            // Writing to a String cannot fail.
            let _ = write!(out, "{byte:02x}");
            out
        })
}

#[derive(Debug, Clone, PartialEq, Eq, thiserror::Error)]
#[error("unknown {kind} {word:?}")]
pub struct UnknownWord {
    pub kind: &'static str,
    pub word: String,
}
