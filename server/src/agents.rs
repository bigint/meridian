//! The bearer tokens agents report with, one per server, made when it
//! joins. Only a token's SHA-256 digest is stored; the token itself is
//! handed to the server once.

use sha2::{Digest as _, Sha256};
use sqlx::PgExecutor;
use time::{Duration, OffsetDateTime};
use uuid::Uuid;

/// Starts every token, so one found in a file or a log is recognisable.
pub const PREFIX: &str = "meridian_";
/// How often `last_used_at` may move: every snapshot authenticates, and the
/// page only needs the minute.
pub const TOUCH_EVERY: Duration = Duration::minutes(1);

/// base58: no 0, O, I or l to misread.
const ALPHABET: &[u8] = b"123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz";
/// Random characters after the prefix: about 234 bits.
const LENGTH: usize = 40;

#[derive(Debug, thiserror::Error)]
pub enum AgentTokenError {
    #[error("{0} agent token")]
    Store(&'static str, #[source] sqlx::Error),
}

/// A row of `agent_tokens`, without its digest.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct AgentToken {
    pub id: Uuid,
    /// The server the token reports for; none once that server's row is
    /// gone.
    pub server_id: Option<Uuid>,
    pub last_used_at: Option<OffsetDateTime>,
    pub revoked_at: Option<OffsetDateTime>,
    pub created_at: OffsetDateTime,
}

/// The stored form of a token (or a join token): its SHA-256.
pub fn digest(token: &str) -> [u8; 32] {
    Sha256::digest(token.as_bytes()).into()
}

/// A fresh token: `prefix` and 40 random base58 characters.
pub fn generate(prefix: &str) -> String {
    let mut token = String::with_capacity(prefix.len() + LENGTH);
    token.push_str(prefix);
    for _ in 0..LENGTH {
        let i = rand::random_range(0..ALPHABET.len());
        token.push(char::from(ALPHABET[i]));
    }
    token
}

/// Stores a new token's digest and returns the row and the token, which is
/// never stored and can't be shown again. Pass a write transaction.
pub async fn create(
    db: impl PgExecutor<'_>,
    label: &str,
    now: OffsetDateTime,
) -> Result<(AgentToken, String), AgentTokenError> {
    let token = generate(PREFIX);
    let digest = digest(&token).to_vec();
    let row = sqlx::query_as::<_, AgentToken>(
        "INSERT INTO agent_tokens (label, digest, created_at, updated_at)
         VALUES ($1, $2, $3, $4)
         RETURNING id, server_id, last_used_at, revoked_at, created_at",
    )
    .bind(label)
    .bind(digest)
    .bind(now)
    .bind(now)
    .fetch_one(db)
    .await
    .map_err(|e| AgentTokenError::Store("create", e))?;
    Ok((row, token))
}

/// The active (unrevoked) token a bearer value names. It only reads:
/// `last_used_at` moves when the snapshot is applied, so a request never
/// waits behind the write lock to authenticate.
pub async fn find(
    db: impl PgExecutor<'_>,
    token: &str,
) -> Result<Option<AgentToken>, AgentTokenError> {
    if token.is_empty() {
        return Ok(None);
    }
    let digest = digest(token).to_vec();
    sqlx::query_as::<_, AgentToken>(
        "SELECT id, server_id, last_used_at, revoked_at, created_at
         FROM agent_tokens WHERE digest = $1 AND revoked_at IS NULL",
    )
    .bind(digest)
    .fetch_optional(db)
    .await
    .map_err(|e| AgentTokenError::Store("find", e))
}

/// The token with this id, revoked or not.
pub async fn get(db: impl PgExecutor<'_>, id: Uuid) -> Result<Option<AgentToken>, AgentTokenError> {
    sqlx::query_as::<_, AgentToken>(
        "SELECT id, server_id, last_used_at, revoked_at, created_at
         FROM agent_tokens WHERE id = $1",
    )
    .bind(id)
    .fetch_optional(db)
    .await
    .map_err(|e| AgentTokenError::Store("find", e))
}

/// Moves `last_used_at` to `now` when it is unset or older than
/// [`TOUCH_EVERY`]. Pass a write transaction.
pub async fn touch(
    db: impl PgExecutor<'_>,
    token: &AgentToken,
    now: OffsetDateTime,
) -> Result<(), AgentTokenError> {
    if token.last_used_at.is_some_and(|at| now - at < TOUCH_EVERY) {
        return Ok(());
    }
    sqlx::query("UPDATE agent_tokens SET last_used_at = $1, updated_at = $2 WHERE id = $3")
        .bind(now)
        .bind(now)
        .bind(token.id)
        .execute(db)
        .await
        .map_err(|e| AgentTokenError::Store("touch", e))?;
    Ok(())
}
