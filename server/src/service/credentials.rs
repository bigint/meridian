//! Registry credentials apply at once and sign in only to their own registry; the API never shows the password.

use std::collections::HashMap;

use meridian_proto::node::RegistryAuth;
use sqlx::PgExecutor;
use time::OffsetDateTime;
use uuid::Uuid;

use crate::registry::registry_host;
use crate::vault::{Binding, Vault, VaultError};

#[derive(Debug, thiserror::Error)]
pub enum CredentialsError {
    #[error("service {service}: registry credentials")]
    Vault {
        service: Uuid,
        #[source]
        source: VaultError,
    },
    #[error("registry credentials")]
    Store(#[from] sqlx::Error),
}

pub async fn credentials(
    db: impl PgExecutor<'_>,
    vault: &Vault,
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
    let password = vault
        .open_str(Binding::Registry { service }, &sealed)
        .map_err(|source| CredentialsError::Vault { service, source })?;
    Ok(Some(RegistryAuth { username, password }))
}

/// A service's credentials as stored, the password still sealed.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct Sealed {
    service_id: Uuid,
    registry: String,
    username: String,
    password: Vec<u8>,
}

impl Sealed {
    /// `None` for an image on another registry.
    pub fn open(
        &self,
        vault: &Vault,
        image: &str,
    ) -> Result<Option<RegistryAuth>, CredentialsError> {
        if self.registry != registry_host(image) {
            return Ok(None);
        }
        let service = self.service_id;
        let password = vault
            .open_str(Binding::Registry { service }, &self.password)
            .map_err(|source| CredentialsError::Vault { service, source })?;
        Ok(Some(RegistryAuth {
            username: self.username.clone(),
            password,
        }))
    }
}

pub async fn sealed_credentials(
    db: impl PgExecutor<'_>,
    services: &[Uuid],
) -> Result<HashMap<Uuid, Sealed>, sqlx::Error> {
    Ok(sqlx::query_as::<_, Sealed>(
        "SELECT service_id, registry, username, password FROM registry_credentials
           WHERE service_id = ANY($1)",
    )
    .bind(services)
    .fetch_all(db)
    .await?
    .into_iter()
    .map(|sealed| (sealed.service_id, sealed))
    .collect())
}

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
