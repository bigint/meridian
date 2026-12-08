use sha2::{Digest as _, Sha256};
use sqlx::PgExecutor;
use time::OffsetDateTime;
use uuid::Uuid;

// So a token found in a file or a log is recognisable.
pub const PREFIX: &str = "meridian_";

// No 0, O, I or l to misread.
const ALPHABET: &[u8] = b"123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz";
// About 234 bits.
const LENGTH: usize = 40;

#[derive(Debug, thiserror::Error)]
pub enum AgentTokenError {
    #[error("{0} agent token")]
    Store(&'static str, #[source] sqlx::Error),
}

#[derive(Clone, Debug, sqlx::FromRow)]
pub struct AgentToken {
    pub id: Uuid,
    pub server_id: Option<Uuid>,
    pub revoked_at: Option<OffsetDateTime>,
    pub created_at: OffsetDateTime,
}

pub fn digest(token: &str) -> [u8; 32] {
    Sha256::digest(token.as_bytes()).into()
}

pub fn generate(prefix: &str) -> String {
    let mut token = String::with_capacity(prefix.len() + LENGTH);
    token.push_str(prefix);
    for _ in 0..LENGTH {
        let i = rand::random_range(0..ALPHABET.len());
        token.push(char::from(ALPHABET[i]));
    }
    token
}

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
         RETURNING id, server_id, revoked_at, created_at",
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

// Only reads, so a request never waits behind the write lock to authenticate.
pub async fn find(
    db: impl PgExecutor<'_>,
    token: &str,
) -> Result<Option<AgentToken>, AgentTokenError> {
    if token.is_empty() {
        return Ok(None);
    }
    let digest = digest(token).to_vec();
    sqlx::query_as::<_, AgentToken>(
        "SELECT id, server_id, revoked_at, created_at
         FROM agent_tokens WHERE digest = $1 AND revoked_at IS NULL",
    )
    .bind(digest)
    .fetch_optional(db)
    .await
    .map_err(|e| AgentTokenError::Store("find", e))
}

pub async fn get(db: impl PgExecutor<'_>, id: Uuid) -> Result<Option<AgentToken>, AgentTokenError> {
    sqlx::query_as::<_, AgentToken>(
        "SELECT id, server_id, revoked_at, created_at
         FROM agent_tokens WHERE id = $1",
    )
    .bind(id)
    .fetch_optional(db)
    .await
    .map_err(|e| AgentTokenError::Store("find", e))
}
