use sqlx::PgExecutor;
use time::OffsetDateTime;

use super::{Binding, Vault, VaultError};

#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub enum Secret {
    CloudflareApiToken,
    GitHubAppKey,
    GitHubWebhook,
}

impl Secret {
    pub fn name(self) -> &'static str {
        match self {
            Self::CloudflareApiToken => "cloudflare_api_token",
            Self::GitHubAppKey => "github_app_key",
            Self::GitHubWebhook => "github_webhook_secret",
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

pub async fn get(
    db: impl PgExecutor<'_>,
    vault: &Vault,
    secret: Secret,
) -> Result<Option<String>, SecretError> {
    let name = secret.name();
    let sealed =
        sqlx::query_scalar::<_, Vec<u8>>("SELECT value FROM global_secrets WHERE name = $1")
            .bind(name)
            .fetch_optional(db)
            .await
            .map_err(|e| SecretError::Read(name, e))?;
    sealed
        .map(|sealed| vault.open_str(Binding::Global(secret), &sealed))
        .transpose()
        .map_err(|e| SecretError::Vault(name, e))
}

pub async fn put(
    db: impl PgExecutor<'_>,
    vault: &Vault,
    secret: Secret,
    value: &str,
    now: OffsetDateTime,
) -> Result<(), SecretError> {
    let name = secret.name();
    let sealed = vault
        .seal_str(Binding::Global(secret), value)
        .map_err(|e| SecretError::Vault(name, e))?;
    sqlx::query(
        "INSERT INTO global_secrets (name, value, updated_at) VALUES ($1, $2, $3)
         ON CONFLICT (name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at",
    )
    .bind(name)
    .bind(sealed)
    .bind(now)
    .execute(db)
    .await
    .map_err(|e| SecretError::Write(name, e))?;
    Ok(())
}

pub async fn delete(db: impl PgExecutor<'_>, secret: Secret) -> Result<bool, SecretError> {
    let name = secret.name();
    let done = sqlx::query("DELETE FROM global_secrets WHERE name = $1")
        .bind(name)
        .execute(db)
        .await
        .map_err(|e| SecretError::Write(name, e))?;
    Ok(done.rows_affected() > 0)
}

pub async fn exists(db: impl PgExecutor<'_>, secret: Secret) -> Result<bool, SecretError> {
    let name = secret.name();
    sqlx::query_scalar::<_, bool>("SELECT EXISTS (SELECT 1 FROM global_secrets WHERE name = $1)")
        .bind(name)
        .fetch_one(db)
        .await
        .map_err(|e| SecretError::Read(name, e))
}
