use super::{Desired, Unit};
use crate::sha256_hex;

impl Unit {
    /// `volume_from` is left out; map keys are sorted so env order can't change it.
    pub fn compute_fingerprint(&self) -> String {
        let unit = Self {
            fingerprint: String::new(),
            volume_from: None,
            ..self.clone()
        };
        sha256_hex(&encode(&unit))
    }
}

impl Desired {
    /// As the fingerprint, with the lists whose order means nothing sorted.
    pub fn compute_revision(&self) -> String {
        let mut desired = Self {
            revision: String::new(),
            ..self.clone()
        };
        desired.units.sort_by(|a, b| a.key.cmp(&b.key));
        desired.remove.sort_unstable();
        desired.drop_volumes.sort_unstable();
        desired.exports.sort_by_key(|export| export.service);
        sha256_hex(&encode(&desired))
    }
}

/// Map keys sorted; it only holds strings, ints, and lists or maps of them, which always encode.
fn encode<T: serde::Serialize>(value: &T) -> Vec<u8> {
    serde_json::to_vec(value).unwrap_or_default()
}
