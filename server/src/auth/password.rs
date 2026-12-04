//! Password hashes: argon2id with the crate's defaults (19 MiB, two passes),
//! stored as PHC strings. Hashing is deliberately slow, so it runs on the
//! blocking pool, never on a runtime thread, and only a few run at once:
//! each holds 19 MiB, and sign-ins from many addresses must not add up to
//! more memory than the server has.

use std::sync::OnceLock;

use argon2::Argon2;
use argon2::password_hash::phc::PasswordHash;
use argon2::password_hash::{PasswordHasher as _, PasswordVerifier as _};
use tokio::sync::Semaphore;

/// Hashes that may run at once; the rest wait their turn.
static RUNNING: Semaphore = Semaphore::const_new(4);

/// The shortest password, in characters.
pub const MIN_LENGTH: usize = 12;
/// The longest password, in characters: the sign-in pages say 12–72, and a
/// cap bounds what one request can make the server hash.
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
}

/// The PHC string of a new hash of `password`, with a fresh salt.
pub async fn hash(password: String) -> Result<String, PasswordError> {
    let _turn = RUNNING.acquire().await.map_err(PasswordError::Closed)?;
    tokio::task::spawn_blocking(move || hash_now(&password))
        .await
        .map_err(PasswordError::Join)?
}

/// Whether `password` matches `hash`. `None` compares against a hash of
/// nothing anyone knows, so an unknown email address costs what a wrong
/// password does, and the two can't be told apart by timing.
pub async fn verify(password: String, hash: Option<String>) -> Result<bool, PasswordError> {
    let _turn = RUNNING.acquire().await.map_err(PasswordError::Closed)?;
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

/// A hash made once per process from random bytes nobody keeps.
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

/// Whether a password is within the length rules, in characters.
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
