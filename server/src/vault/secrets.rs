//! Meridian's own secrets (the GitHub token, the Cloudflare API token, the
//! ClickHouse password), kept sealed in `global_secrets`, one row per name.

use sqlx::SqliteExecutor;
use time::OffsetDateTime;

use super::{Binding, Vault, VaultError};

/// One of Meridian's own secrets.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub enum Secret {
    /// The GitHub token kept in settings, used before `GITHUB_PAT`.
    GitHubToken,
    /// The Cloudflare API token the tunnel and DNS are managed with.
    CloudflareApiToken,
    /// The password of the ClickHouse history is kept in.
    ClickHousePassword,
}

impl Secret {
    /// Its name in `global_secrets` and in its AAD.
    pub fn name(self) -> &'static str {
        match self {
            Self::GitHubToken => "github_token",
            Self::CloudflareApiToken => "cloudflare_api_token",
            Self::ClickHousePassword => "clickhouse_password",
        }
    }
}

#[derive(Debug, thiserror::Error)]
pub enum SecretError {
    #[error("read the {0} secret")]
    Read(&'static str, #[source] sqlx::Error),
    #[error("write the {0} secret")]
    Write(&'static str, #[source] sqlx::Error),
    #[error("the {0} secret")]
    Vault(&'static str, #[source] VaultError),
}

/// The secret's value, or `None` when none is kept.
pub async fn get(
    db: impl SqliteExecutor<'_>,
    vault: &Vault,
    secret: Secret,
) -> Result<Option<String>, SecretError> {
    let name = secret.name();
    let sealed = sqlx::query_scalar!("SELECT value FROM global_secrets WHERE name = ?", name)
        .fetch_optional(db)
        .await
        .map_err(|e| SecretError::Read(name, e))?;
    sealed
        .map(|sealed| vault.open_str(Binding::Global(secret), &sealed))
        .transpose()
        .map_err(|e| SecretError::Vault(name, e))
}

/// Keeps `value` as the secret, replacing any kept before. Pass a write
/// transaction.
pub async fn put(
    db: impl SqliteExecutor<'_>,
    vault: &Vault,
    secret: Secret,
    value: &str,
    now: OffsetDateTime,
) -> Result<(), SecretError> {
    let name = secret.name();
    let sealed = vault
        .seal_str(Binding::Global(secret), value)
        .map_err(|e| SecretError::Vault(name, e))?;
    let at = now.unix_timestamp();
    sqlx::query!(
        "INSERT INTO global_secrets (name, value, updated_at) VALUES (?, ?, ?)
         ON CONFLICT (name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at",
        name,
        sealed,
        at
    )
    .execute(db)
    .await
    .map_err(|e| SecretError::Write(name, e))?;
    Ok(())
}

/// Forgets the secret. Returns whether one was kept. Pass a write
/// transaction.
pub async fn delete(db: impl SqliteExecutor<'_>, secret: Secret) -> Result<bool, SecretError> {
    let name = secret.name();
    let done = sqlx::query!("DELETE FROM global_secrets WHERE name = ?", name)
        .execute(db)
        .await
        .map_err(|e| SecretError::Write(name, e))?;
    Ok(done.rows_affected() > 0)
}

/// Whether the secret is kept, without opening it: for pages that only say
/// "set" or "not set", which works even without `MERIDIAN_SECRETS_KEY`.
pub async fn exists(db: impl SqliteExecutor<'_>, secret: Secret) -> Result<bool, SecretError> {
    let name = secret.name();
    sqlx::query_scalar!(
        r#"SELECT EXISTS (SELECT 1 FROM global_secrets WHERE name = ?) AS "kept: bool""#,
        name
    )
    .fetch_one(db)
    .await
    .map_err(|e| SecretError::Read(name, e))
}
