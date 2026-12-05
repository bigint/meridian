//! Encrypts secret values before Meridian stores them, so the database holds
//! only ciphertext. The key is `MERIDIAN_SECRETS_KEY`.
//!
//! Each value is sealed with AES-256-GCM under a fresh random 12-byte nonce,
//! and stored as one BLOB: the nonce, then the ciphertext and its tag. The
//! additional authenticated data binds the value to what it was sealed for (a
//! [`Binding`]), so a value copied to another row, another service or another
//! name fails to open instead of being handed out as something else. Global
//! secrets and per-purpose values have different AAD prefixes (`global/` and
//! `for/`), so neither ever opens as the other.

pub mod check;
pub mod secrets;

use std::fmt;
use uuid::Uuid;

use aes_gcm::aead::{Aead, KeyInit, Nonce, Payload};
use aes_gcm::{Aes256Gcm, Key};

pub use self::check::{KeyCheckError, check_key};
pub use self::secrets::Secret;

/// The key length in bytes: AES-256.
pub const KEY_SIZE: usize = 32;
/// The nonce length in bytes, which starts every sealed value.
pub const NONCE_SIZE: usize = 12;
/// The authentication tag's length in bytes, which ends every sealed value.
pub const TAG_SIZE: usize = 16;

#[derive(Debug, thiserror::Error)]
pub enum VaultError {
    /// Shorter than a nonce and a tag: nothing [`Vault::seal`] made.
    #[error("vault: sealed value too short")]
    TooShort,
    /// The key, the binding or the bytes differ from what was sealed.
    #[error("vault: value does not open")]
    DoesNotOpen,
    #[error("vault: value does not seal")]
    DoesNotSeal,
}

/// What a value is sealed for. Opening needs the same binding.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Binding<'a> {
    /// One of Meridian's own secrets: AAD `global/<name>`.
    Global(Secret),
    /// One of a service's variables as it is stored: AAD
    /// `for/service/<id>/variable/<name>`.
    Variable { service: Uuid, name: &'a str },
    /// The variables a deployment runs with, as one JSON object: AAD
    /// `for/service/<id>/deployment`.
    Deployment { service: Uuid },
    /// The password an image service's registry takes: AAD
    /// `for/service/<id>/registry`.
    Registry { service: Uuid },
    /// The Cloudflare tunnel's connector token: AAD `for/tunnel/1/token`.
    TunnelToken,
    /// The account's check that the key is the records' own: AAD
    /// `for/account/1/key-check`.
    KeyCheck,
}

impl fmt::Display for Binding<'_> {
    /// The AAD.
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Global(secret) => write!(f, "global/{}", secret.name()),
            Self::Variable { service, name } => write!(f, "for/service/{service}/variable/{name}"),
            Self::Deployment { service } => write!(f, "for/service/{service}/deployment"),
            Self::Registry { service } => write!(f, "for/service/{service}/registry"),
            Self::TunnelToken => f.write_str("for/tunnel/1/token"),
            Self::KeyCheck => f.write_str("for/account/1/key-check"),
        }
    }
}

/// Seals and opens values with one key. Cloning it is cheap.
#[derive(Clone)]
pub struct Vault {
    cipher: Aes256Gcm,
}

impl fmt::Debug for Vault {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str("Vault")
    }
}

impl Vault {
    /// A vault for `key`.
    pub fn new(key: &[u8; KEY_SIZE]) -> Self {
        Self {
            cipher: Aes256Gcm::new(&Key::<Aes256Gcm>::from(*key)),
        }
    }

    /// Encrypts `value` for `binding`: the nonce, then the ciphertext.
    pub fn seal(&self, binding: Binding<'_>, value: &[u8]) -> Result<Vec<u8>, VaultError> {
        let mut nonce = [0u8; NONCE_SIZE];
        rand::fill(&mut nonce);
        let aad = binding.to_string();
        let sealed = self
            .cipher
            .encrypt(
                &Nonce::<Aes256Gcm>::from(nonce),
                Payload {
                    msg: value,
                    aad: aad.as_bytes(),
                },
            )
            .map_err(|_| VaultError::DoesNotSeal)?;
        let mut out = Vec::with_capacity(NONCE_SIZE + sealed.len());
        out.extend_from_slice(&nonce);
        out.extend_from_slice(&sealed);
        Ok(out)
    }

    /// Decrypts a value [`Vault::seal`] sealed for the same binding.
    pub fn open(&self, binding: Binding<'_>, sealed: &[u8]) -> Result<Vec<u8>, VaultError> {
        if sealed.len() < NONCE_SIZE + TAG_SIZE {
            return Err(VaultError::TooShort);
        }
        let (nonce, ciphertext) = sealed
            .split_first_chunk::<NONCE_SIZE>()
            .ok_or(VaultError::TooShort)?;
        let aad = binding.to_string();
        self.cipher
            .decrypt(
                &Nonce::<Aes256Gcm>::from(*nonce),
                Payload {
                    msg: ciphertext,
                    aad: aad.as_bytes(),
                },
            )
            .map_err(|_| VaultError::DoesNotOpen)
    }

    /// [`Vault::seal`] for text.
    pub fn seal_str(&self, binding: Binding<'_>, value: &str) -> Result<Vec<u8>, VaultError> {
        self.seal(binding, value.as_bytes())
    }

    /// [`Vault::open`] for text. Text that isn't UTF-8 does not open.
    pub fn open_str(&self, binding: Binding<'_>, sealed: &[u8]) -> Result<String, VaultError> {
        String::from_utf8(self.open(binding, sealed)?).map_err(|_| VaultError::DoesNotOpen)
    }
}
