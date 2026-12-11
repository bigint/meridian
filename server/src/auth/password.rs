//! Hashing holds 19 MiB, so it runs on the blocking pool and only a few at once.

use std::sync::OnceLock;

use argon2::Argon2;
use argon2::password_hash::phc::PasswordHash;
use argon2::password_hash::{PasswordHasher as _, PasswordVerifier as _};
use tokio::sync::Semaphore;

static RUNNING: Semaphore = Semaphore::const_new(4);

pub const MIN_LENGTH: usize = 12;
// A cap bounds what one request can make the server hash.
pub const MAX_LENGTH: usize = 72;

#[derive(Debug, thiserror::Error)]
pub enum PasswordError {
    #[error("hash password: {0}")]
    Hash(argon2::password_hash::Error),
    #[error("check password: {0}")]
    Check(argon2::password_hash::Error),
    #[error("password hashing stopped")]
    Join(#[source] tokio::task::JoinError),
    #[error("password hashing stopped")]
    Closed(#[source] tokio::sync::AcquireError),
    #[error("every password check is in use")]
    Busy,
}

pub async fn hash(password: String) -> Result<String, PasswordError> {
    let _turn = RUNNING.acquire().await.map_err(PasswordError::Closed)?;
    tokio::task::spawn_blocking(move || hash_now(&password))
        .await
        .map_err(PasswordError::Join)?
}

// `None` checks against a dummy hash, so an unknown email can't be told apart by timing.
// Busy rather than waiting, so a flood of sign-ins can't queue the owner out.
pub async fn verify(password: String, hash: Option<String>) -> Result<bool, PasswordError> {
    let _turn = RUNNING.try_acquire().map_err(|_| PasswordError::Busy)?;
    tokio::task::spawn_blocking(move || {
        let hash = match hash {
            Some(hash) => hash,
            None => dummy()?.to_owned(),
        };
        match Argon2::default().verify_password(password.as_bytes(), hash.as_str()) {
            Ok(()) => Ok(true),
            Err(argon2::password_hash::Error::PasswordInvalid) => Ok(false),
            Err(err) => Err(PasswordError::Check(err)),
        }
    })
    .await
    .map_err(PasswordError::Join)?
}

fn hash_now(password: &str) -> Result<String, PasswordError> {
    let hash: PasswordHash = Argon2::default()
        .hash_password(password.as_bytes())
        .map_err(PasswordError::Hash)?;
    Ok(hash.to_string())
}

fn dummy() -> Result<&'static str, PasswordError> {
    static DUMMY: OnceLock<String> = OnceLock::new();
    if let Some(hash) = DUMMY.get() {
        return Ok(hash);
    }
    let mut secret = [0u8; 32];
    rand::fill(&mut secret);
    let hash = hash_now(&hex::encode(secret))?;
    Ok(DUMMY.get_or_init(|| hash))
}

pub fn length_problem(password: &str) -> Option<String> {
    let chars = password.chars().count();
    if chars < MIN_LENGTH {
        Some(format!("is too short (minimum is {MIN_LENGTH} characters)"))
    } else if chars > MAX_LENGTH {
        Some(format!("is too long (maximum is {MAX_LENGTH} characters)"))
    } else {
        None
    }
}
