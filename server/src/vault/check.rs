//! Fails at start when `MERIDIAN_SECRETS_KEY` isn't the records' key, rather than on every secret later.

use super::{Binding, Vault};
use crate::store::Store;

const CHECK: &[u8] = b"meridian secrets key";

#[derive(Debug, thiserror::Error)]
pub enum KeyCheckError {
    #[error(
        "MERIDIAN_SECRETS_KEY is not the key these records were sealed with: \
         restore the key that was in /etc/meridian/meridian.env"
    )]
    WrongKey,
    #[error("check MERIDIAN_SECRETS_KEY")]
    Store(#[from] sqlx::Error),
}

pub async fn check_key(store: &Store, vault: &Vault) -> Result<(), KeyCheckError> {
    let check = sqlx::query_scalar::<_, Option<Vec<u8>>>(
        "SELECT secrets_key_check FROM account WHERE id = 1",
    )
    .fetch_one(store.read())
    .await?;
    if let Some(sealed) = check {
        return match vault.open(Binding::KeyCheck, &sealed) {
            Ok(value) if value == CHECK => Ok(()),
            _ => Err(KeyCheckError::WrongKey),
        };
    }
    let sealed = vault
        .seal(Binding::KeyCheck, CHECK)
        .map_err(|_| KeyCheckError::WrongKey)?;
    let mut tx = store.write().await?;
    sqlx::query(
        "UPDATE account SET secrets_key_check = $1 WHERE id = 1 AND secrets_key_check IS NULL",
    )
    .bind(sealed)
    .execute(&mut *tx)
    .await?;
    tx.commit().await?;
    Ok(())
}
