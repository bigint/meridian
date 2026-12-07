//! AES-256-GCM; the AAD binds each value to its [`Binding`], so a value copied elsewhere fails to open.

pub mod check;
pub mod secrets;

use std::fmt;
use uuid::Uuid;

use aes_gcm::aead::{Aead, KeyInit, Nonce, Payload};
use aes_gcm::{Aes256Gcm, Key};

pub use self::check::{KeyCheckError, check_key};
pub use self::secrets::Secret;

pub const KEY_SIZE: usize = 32;
pub const NONCE_SIZE: usize = 12;
pub const TAG_SIZE: usize = 16;

#[derive(Debug, thiserror::Error)]
pub enum VaultError {
    #[error("vault: sealed value too short")]
    TooShort,
    #[error("vault: value does not open")]
    DoesNotOpen,
    #[error("vault: value does not seal")]
    DoesNotSeal,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Binding<'a> {
    Global(Secret),
    Variable { service: Uuid, name: &'a str },
    Deployment { service: Uuid },
    Registry { service: Uuid },
    TunnelToken,
    KeyCheck,
}

impl fmt::Display for Binding<'_> {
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
    pub fn new(key: &[u8; KEY_SIZE]) -> Self {
        Self {
            cipher: Aes256Gcm::new(&Key::<Aes256Gcm>::from(*key)),
        }
    }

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

    pub fn seal_str(&self, binding: Binding<'_>, value: &str) -> Result<Vec<u8>, VaultError> {
        self.seal(binding, value.as_bytes())
    }

    pub fn open_str(&self, binding: Binding<'_>, sealed: &[u8]) -> Result<String, VaultError> {
        String::from_utf8(self.open(binding, sealed)?).map_err(|_| VaultError::DoesNotOpen)
    }
}
