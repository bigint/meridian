//! The hashes that identify a unit and a desired state. Meridian computes
//! both and a node compares them, so the encoding below must stay as it is:
//! changing it makes every node redeploy each unit whose bytes changed.

use std::borrow::Cow;

use super::{Desired, Unit};
use crate::sha256_hex;

impl Unit {
    /// The SHA-256, in hex, of this unit's JSON with its fingerprint empty.
    /// Map keys are sorted, so the order the environment was built in
    /// cannot change it.
    pub fn compute_fingerprint(&self) -> String {
        let unit = Self {
            fingerprint: String::new(),
            ..self.clone()
        };
        sha256_hex(&encode(&unit))
    }

    /// The fingerprint Meridian sent, or [`Unit::compute_fingerprint`] when it
    /// sent none.
    pub fn current_fingerprint(&self) -> Cow<'_, str> {
        if self.fingerprint.is_empty() {
            Cow::Owned(self.compute_fingerprint())
        } else {
            Cow::Borrowed(&self.fingerprint)
        }
    }
}

impl Desired {
    /// The SHA-256, in hex, that identifies this desired state, its own
    /// revision aside. Units are taken in key order and removals sorted, so
    /// the order they were listed in does not matter. Each entry is tagged
    /// and NUL- and newline-separated, so no two different sets of entries
    /// hash the same input. The tunnel's token goes in only as its own hash.
    pub fn compute_revision(&self) -> String {
        let mut units: Vec<&Unit> = self.units.iter().collect();
        units.sort_by(|a, b| a.key.cmp(&b.key));
        let mut removes: Vec<&str> = self.remove.iter().map(String::as_str).collect();
        removes.sort_unstable();

        let mut input = Vec::with_capacity(256);
        input.extend_from_slice(b"mesh\0");
        input.extend_from_slice(&encode(&self.mesh));
        input.push(b'\n');
        if let Some(tunnel) = &self.tunnel {
            push_line(
                &mut input,
                &["tunnel", &sha256_hex(tunnel.token.as_bytes())],
            );
        }
        // A BTreeMap holds its hosts sorted.
        for (host, addrs) in &self.routes {
            push_line(&mut input, &["route", host, &addrs.join(",")]);
        }
        for peer in &self.proxy_peers {
            push_line(&mut input, &["proxy_peer", &peer.to_string()]);
        }
        for (name, addrs) in &self.internal {
            let addrs: Vec<String> = addrs.iter().map(ToString::to_string).collect();
            push_line(&mut input, &["internal", name, &addrs.join(",")]);
        }
        for unit in units {
            push_line(
                &mut input,
                &["unit", &unit.key, &unit.current_fingerprint()],
            );
        }
        for key in removes {
            push_line(&mut input, &["remove", key]);
        }
        let mut drops = self.drop_volumes.clone();
        drops.sort_unstable();
        for service in drops {
            push_line(&mut input, &["drop_volume", &service.to_string()]);
        }
        sha256_hex(&input)
    }
}

/// `value`'s compact JSON, map keys sorted (units and meshes keep maps as
/// `BTreeMap`s). They hold only strings, integers, and lists and maps of
/// strings, which always encode.
fn encode<T: serde::Serialize>(value: &T) -> Vec<u8> {
    serde_json::to_vec(value).unwrap_or_default()
}

/// One entry of a revision's input: its fields joined by NUL, then a newline.
fn push_line(input: &mut Vec<u8>, fields: &[&str]) {
    for (i, field) in fields.iter().enumerate() {
        if i > 0 {
            input.push(0);
        }
        input.extend_from_slice(field.as_bytes());
    }
    input.push(b'\n');
}
