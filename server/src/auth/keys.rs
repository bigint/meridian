//! Keys derived from `MERIDIAN_SECRET_KEY`, so the install keeps one secret
//! and nothing derived from it needs storing.

use hkdf::Hkdf;
use sha2::Sha256;

/// `N` bytes of HKDF-SHA256 of `secret`, with no salt, for `info`.
pub fn derive_key<const N: usize>(secret: &str, info: &str) -> [u8; N] {
    // The one way expand can fail, checked when the caller compiles.
    const { assert!(N <= 255 * 32, "HKDF-SHA256 gives at most 8160 bytes") };
    let mut key = [0u8; N];
    let expanded = Hkdf::<Sha256>::new(None, secret.as_bytes()).expand(info.as_bytes(), &mut key);
    debug_assert!(expanded.is_ok());
    key
}

/// The code that opens first run: 20 hex characters derived from the
/// secret, so it needs no storage and survives restarts.
pub fn setup_code(secret: &str) -> String {
    hex::encode(derive_key::<10>(secret, "meridian first run"))
}
