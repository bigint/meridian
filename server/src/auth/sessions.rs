//! Sessions: one per sign-in, kept on the server behind the
//! `meridian_session` cookie. The cookie carries a random token; the database
//! keeps only its SHA-256, so neither a copy of the database nor a log line
//! signs anyone in. A session ends when it goes unused for
//! [`IDLE_TIMEOUT`], or [`MAX_AGE`] after it began, however used.

use base64::Engine as _;
use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use sha2::{Digest as _, Sha256};
use time::macros::format_description;
use time::{Duration, OffsetDateTime};

use super::{Auth, AuthError, User};
use crate::store;

/// The cookie's name, which the Next.js proxy checks for too.
pub const COOKIE: &str = "meridian_session";
/// A session nobody has used for this long ends.
pub const IDLE_TIMEOUT: Duration = Duration::days(14);
/// A session ends this long after it began, however used.
pub const MAX_AGE: Duration = Duration::days(90);
/// The least time between moves of a session's `last_used_at`, so reading
/// pages doesn't make every request a write.
pub const TOUCH_EVERY: Duration = Duration::hours(1);

/// One sign-in.
#[derive(Clone, Debug)]
pub struct Session {
    pub id: i64,
    pub user_id: i64,
    pub created_at: OffsetDateTime,
    pub last_used_at: OffsetDateTime,
}

impl Session {
    /// When the session lapses if it isn't used again.
    pub fn expires_at(&self) -> OffsetDateTime {
        (self.last_used_at + IDLE_TIMEOUT).min(self.created_at + MAX_AGE)
    }
}

/// The secret a session's cookie carries: 32 random bytes, base64url.
#[derive(Clone)]
pub struct SessionToken(String);

impl SessionToken {
    fn generate() -> Self {
        let mut bytes = [0u8; 32];
        rand::fill(&mut bytes);
        Self(URL_SAFE_NO_PAD.encode(bytes))
    }

    pub fn as_str(&self) -> &str {
        &self.0
    }
}

impl std::fmt::Debug for SessionToken {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("SessionToken(..)")
    }
}

/// A session and its user's name and address, as `resume_session` reads them.
#[derive(sqlx::FromRow)]
struct SessionRow {
    id: i64,
    user_id: i64,
    created_at: OffsetDateTime,
    last_used_at: OffsetDateTime,
    name: String,
    email_address: String,
}

fn digest(token: &str) -> Vec<u8> {
    Sha256::digest(token.as_bytes()).to_vec()
}

impl Auth {
    /// Records a sign-in for the user and returns the session and the token
    /// its cookie carries.
    pub async fn start_session(&self, user_id: i64) -> Result<(Session, SessionToken), AuthError> {
        let token = SessionToken::generate();
        let token_digest = digest(token.as_str());
        let now = store::now();
        let mut tx = self
            .store()
            .write()
            .await
            .map_err(AuthError::store("start session"))?;
        let id = sqlx::query_scalar::<_, i64>(
            "INSERT INTO sessions (user_id, token_digest, created_at, last_used_at)
             VALUES ($1, $2, $3, $4) RETURNING id",
        )
        .bind(user_id)
        .bind(token_digest)
        .bind(now)
        .bind(now)
        .fetch_one(&mut *tx)
        .await
        .map_err(AuthError::store("start session"))?;
        tx.commit()
            .await
            .map_err(AuthError::store("start session"))?;
        let session = Session {
            id,
            user_id,
            created_at: now,
            last_used_at: now,
        };
        Ok((session, token))
    }

    /// The session a cookie's token names and its user, while the session is
    /// active. Its `last_used_at` moves when it hasn't for [`TOUCH_EVERY`].
    pub async fn resume_session(&self, token: &str) -> Result<Option<(Session, User)>, AuthError> {
        if token.is_empty() {
            return Ok(None);
        }
        let token_digest = digest(token);
        let row = sqlx::query_as::<_, SessionRow>(
            "SELECT sessions.id, sessions.user_id, sessions.created_at, sessions.last_used_at,
                    users.name, users.email_address
             FROM sessions JOIN users ON users.id = sessions.user_id
             WHERE sessions.token_digest = $1",
        )
        .bind(token_digest)
        .fetch_optional(self.store().read())
        .await
        .map_err(AuthError::store("find session"))?;
        let Some(row) = row else { return Ok(None) };

        let mut session = Session {
            id: row.id,
            user_id: row.user_id,
            created_at: row.created_at,
            last_used_at: row.last_used_at,
        };
        let now = store::now();
        if now > session.expires_at() {
            return Ok(None);
        }
        if now - session.last_used_at > TOUCH_EVERY {
            let mut tx = self
                .store()
                .write()
                .await
                .map_err(AuthError::store("touch session"))?;
            sqlx::query("UPDATE sessions SET last_used_at = $1 WHERE id = $2")
                .bind(now)
                .bind(session.id)
                .execute(&mut *tx)
                .await
                .map_err(AuthError::store("touch session"))?;
            tx.commit()
                .await
                .map_err(AuthError::store("touch session"))?;
            session.last_used_at = now;
        }
        let user = User {
            id: row.user_id,
            name: row.name,
            email_address: row.email_address,
        };
        Ok(Some((session, user)))
    }

    /// Deletes the session. One already gone is not an error.
    pub async fn end_session(&self, id: i64) -> Result<(), AuthError> {
        let mut tx = self
            .store()
            .write()
            .await
            .map_err(AuthError::store("end session"))?;
        sqlx::query("DELETE FROM sessions WHERE id = $1")
            .bind(id)
            .execute(&mut *tx)
            .await
            .map_err(AuthError::store("end session"))?;
        tx.commit().await.map_err(AuthError::store("end session"))
    }

    /// Deletes the sessions [`Auth::resume_session`] would refuse: unused
    /// for [`IDLE_TIMEOUT`], or begun more than [`MAX_AGE`] ago. Returns how
    /// many.
    pub async fn delete_expired_sessions(&self) -> Result<u64, AuthError> {
        let now = store::now();
        let idle_before = now - IDLE_TIMEOUT;
        let started_before = now - MAX_AGE;
        let mut tx = self
            .store()
            .write()
            .await
            .map_err(AuthError::store("delete expired sessions"))?;
        let done = sqlx::query("DELETE FROM sessions WHERE last_used_at < $1 OR created_at < $2")
            .bind(idle_before)
            .bind(started_before)
            .execute(&mut *tx)
            .await
            .map_err(AuthError::store("delete expired sessions"))?;
        tx.commit()
            .await
            .map_err(AuthError::store("delete expired sessions"))?;
        Ok(done.rows_affected())
    }

    /// The `Set-Cookie` value that signs this session in. It expires when the
    /// session can last no longer; the server alone decides whether it is
    /// still good, so it is never renewed.
    pub fn session_cookie(&self, session: &Session, token: &SessionToken) -> String {
        let expires = (session.created_at + MAX_AGE)
            .format(format_description!(
                "[weekday repr:short], [day] [month repr:short] [year] [hour]:[minute]:[second] GMT"
            ))
            .unwrap_or_default();
        let secure = if self.https() { "; Secure" } else { "" };
        format!(
            "{COOKIE}={}; Path=/; Expires={expires}; HttpOnly{secure}; SameSite=Lax",
            token.as_str()
        )
    }

    /// The `Set-Cookie` value that signs the browser out.
    pub fn cleared_cookie(&self) -> String {
        let secure = if self.https() { "; Secure" } else { "" };
        format!("{COOKIE}=; Path=/; Max-Age=0; HttpOnly{secure}; SameSite=Lax")
    }
}
