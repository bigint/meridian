//! Wire types shared by two or more Meridian components, and the little
//! each of their processes needs alike.
//!
//! A type lives here when one component writes it and another reads it, so
//! both sides compile against the same definition. Each module is one
//! contract: [`node`] between Meridian and `meridian-node`, [`build`]
//! between Meridian and `meridian-builder`, [`agent`] between Meridian and
//! the agent, [`access`] between the proxy and the agent, and [`proxy`] the
//! proxy's control API, with its client, between `meridian-node` and the
//! proxy. [`container`] is how meridian-node names the containers the agent
//! reads back, and [`duration`] how logs write durations. [`fs`], [`runtime`]
//! and [`tls`] are what every Meridian binary does the same way: state files
//! written atomically, its version, logs, errors and signals, and TLS.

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

/// The SHA-256 of `data`, in lowercase hex.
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

/// A word that names none of an enum's values, as read back from storage.
#[derive(Debug, Clone, PartialEq, Eq, thiserror::Error)]
#[error("unknown {kind} {word:?}")]
pub struct UnknownWord {
    pub kind: &'static str,
    pub word: String,
}
