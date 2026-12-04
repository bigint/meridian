//! How Meridian reaches Cloudflare: the API token, and the account the
//! token's zones are in, where the tunnel is made.

use std::collections::BTreeMap;

use time::OffsetDateTime;

use super::{ApiAnswer, Client, CloudflareError, rows, token};
use crate::store::Store;
use crate::vault::{Secret, Vault, secrets};

/// The token and its account.
pub(super) struct Settings {
    pub token: String,
    pub account_id: String,
}

/// The settings, or `None` while no token is kept (or no vault opens it).
pub(super) async fn load(
    store: &Store,
    vault: Option<&Vault>,
) -> Result<Option<Settings>, CloudflareError> {
    let Some(token) = token(store, vault).await? else {
        return Ok(None);
    };
    let account = rows::account(store.read()).await?;
    Ok(account.map(|account_id| Settings { token, account_id }))
}

/// Checks `client`'s token by listing the zones it can see, then seals it
/// with the account they are in. A tunnel serves only its own account's
/// zones, so the zones must all be in one. Returns the account's name.
pub(super) async fn check_and_keep(
    store: &Store,
    vault: Option<&Vault>,
    client: &Client,
    token: &str,
    now: OffsetDateTime,
) -> Result<String, CloudflareError> {
    let vault = vault.ok_or(CloudflareError::NoVault)?;
    let zones = client.list_zones().await?;
    let Some(first) = zones.first() else {
        return Err(CloudflareError::Api(ApiAnswer::refused(
            "the token can't see any zone: give it Zone · Zone · Read".to_owned(),
        )));
    };
    let accounts: BTreeMap<&str, &str> = zones
        .iter()
        .map(|z| (z.account.id.as_str(), z.account.name.as_str()))
        .collect();
    if accounts.len() > 1 {
        let mut names: Vec<&str> = accounts.into_values().collect();
        names.sort_unstable();
        return Err(CloudflareError::Api(ApiAnswer::refused(format!(
            "the token sees zones in {} accounts ({}): give it one account's zones",
            names.len(),
            names.join(", ")
        ))));
    }
    let account = first.account.clone();
    let mut tx = store.write().await?;
    secrets::put(&mut *tx, vault, Secret::CloudflareApiToken, token, now).await?;
    rows::put_account(&mut *tx, &account.id, now).await?;
    tx.commit().await?;
    Ok(account.name)
}
