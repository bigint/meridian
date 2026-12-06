//! The credentials an image service's private registry takes, kept in
//! `registry_credentials` with the password sealed for the service, and
//! the registry they are for. They apply at once, not with the next deploy:
//! they are access to the image, not part of what runs. They sign in only
//! to an image on their registry: one on another is pulled without them.
//! The API shows the registry and the username, never the password.

use meridian_proto::node::RegistryAuth;
use sqlx::PgExecutor;
use time::OffsetDateTime;
use uuid::Uuid;

use crate::registry::registry_host;
use crate::vault::{Binding, Vault, VaultError};

#[derive(Debug, thiserror::Error)]
pub enum CredentialsError {
    #[error("service {0}: its registry credentials need MERIDIAN_SECRETS_KEY")]
    NoVault(Uuid),
    #[error("service {service}: registry credentials")]
    Vault {
        service: Uuid,
        #[source]
        source: VaultError,
    },
    #[error("registry credentials")]
    Store(#[from] sqlx::Error),
}

/// The service's registry credentials to pull `image` with, opened; `None`
/// when it has none for the image's registry.
pub async fn credentials(
    db: impl PgExecutor<'_>,
    vault: Option<&Vault>,
    service: Uuid,
    image: &str,
) -> Result<Option<RegistryAuth>, CredentialsError> {
    let Some((username, sealed)) = sqlx::query_as::<_, (String, Vec<u8>)>(
        "SELECT username, password FROM registry_credentials
           WHERE service_id = $1 AND registry = $2",
    )
    .bind(service)
    .bind(registry_host(image))
    .fetch_optional(db)
    .await?
    else {
        return Ok(None);
    };
    let vault = vault.ok_or(CredentialsError::NoVault(service))?;
    let password = vault
        .open_str(Binding::Registry { service }, &sealed)
        .map_err(|source| CredentialsError::Vault { service, source })?;
    Ok(Some(RegistryAuth { username, password }))
}

/// The registry the service's credentials are for, and their username,
/// without opening the password; `None` when it has none.
pub async fn registry_account(
    db: impl PgExecutor<'_>,
    service: Uuid,
) -> Result<Option<(String, String)>, sqlx::Error> {
    sqlx::query_as::<_, (String, String)>(
        "SELECT registry, username FROM registry_credentials WHERE service_id = $1",
    )
    .bind(service)
    .fetch_optional(db)
    .await
}

/// Keeps `auth` as the service's registry credentials for `image`'s
/// registry, replacing any kept before, for whichever registry. Pass a
/// write transaction.
pub async fn set_credentials(
    db: impl PgExecutor<'_>,
    vault: &Vault,
    service: Uuid,
    image: &str,
    auth: &RegistryAuth,
    now: OffsetDateTime,
) -> Result<(), CredentialsError> {
    let sealed = vault
        .seal_str(Binding::Registry { service }, &auth.password)
        .map_err(|source| CredentialsError::Vault { service, source })?;
    sqlx::query(
        "INSERT INTO registry_credentials (service_id, registry, username, password, updated_at)
           VALUES ($1, $2, $3, $4, $5)
         ON CONFLICT (service_id) DO UPDATE SET registry = excluded.registry,
           username = excluded.username, password = excluded.password,
           updated_at = excluded.updated_at",
    )
    .bind(service)
    .bind(registry_host(image))
    .bind(&auth.username)
    .bind(sealed)
    .bind(now)
    .execute(db)
    .await?;
    Ok(())
}

/// Forgets the service's registry credentials. Returns whether it had
/// some. Pass a write transaction.
pub async fn clear_credentials(
    db: impl PgExecutor<'_>,
    service: Uuid,
) -> Result<bool, sqlx::Error> {
    let done = sqlx::query("DELETE FROM registry_credentials WHERE service_id = $1")
        .bind(service)
        .execute(db)
        .await?;
    Ok(done.rows_affected() > 0)
}
