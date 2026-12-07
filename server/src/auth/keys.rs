//! Derived from `MERIDIAN_SECRET_KEY`, so nothing derived needs storing.

use hkdf::Hkdf;
use sha2::Sha256;

pub fn derive_key<const N: usize>(secret: &str, info: &str) -> [u8; N] {
    // The one way expand can fail, checked when the caller compiles.
    const { assert!(N <= 255 * 32, "HKDF-SHA256 gives at most 8160 bytes") };
    let mut key = [0u8; N];
    let expanded = Hkdf::<Sha256>::new(None, secret.as_bytes()).expand(info.as_bytes(), &mut key);
    debug_assert!(expanded.is_ok());
    key
}

// Derived, so it needs no storage and survives restarts.
pub fn setup_code(secret: &str) -> String {
    hex::encode(derive_key::<10>(secret, "meridian first run"))
}
