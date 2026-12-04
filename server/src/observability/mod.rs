//! Owned by server-obs: the ClickHouse connection Meridian was given, as
//! Settings saves it: the URL, user and database in `observability`, the
//! password sealed as the global secret `clickhouse_password`, and the
//! retention days beside them. Loading it at start, saving it (from Settings
//! or the dev seed), and clearing it on disconnect.
//!
//! Its endpoints are in `api::observability`.

use time::OffsetDateTime;

use crate::clickhouse::{Conn, Retention};
use crate::store::{Store, Tx};
use crate::vault::secrets::{self, SecretError};
use crate::vault::{Secret, Vault};

#[derive(Debug, thiserror::Error)]
pub enum ObservabilityError {
    /// The password can't be sealed or opened without a vault.
    #[error("observability: keeping the ClickHouse password needs MERIDIAN_SECRETS_KEY")]
    NoVault,
    #[error("observability: the settings")]
    Store(#[from] sqlx::Error),
    #[error("observability")]
    Secret(#[from] SecretError),
}

/// The settings row: retention, and where the saved connection points.
#[derive(Clone, Debug)]
pub struct Settings {
    pub retention: Retention,
    /// Blank fields are `None`; no URL means nothing is saved.
    pub url: Option<String>,
    pub user: Option<String>,
    pub database: Option<String>,
    pub connected_at: Option<OffsetDateTime>,
}

/// The settings as kept.
pub async fn settings(store: &Store) -> Result<Settings, sqlx::Error> {
    let row = sqlx::query!(
        "SELECT event_days, metrics_days, clickhouse_url, clickhouse_user, clickhouse_database,
           connected_at
         FROM observability WHERE id = 1"
    )
    .fetch_optional(store.read())
    .await?;
    let blank = |s: Option<String>| s.filter(|s| !s.is_empty());
    Ok(row.map_or_else(
        || Settings {
            retention: Retention::default(),
            url: None,
            user: None,
            database: None,
            connected_at: None,
        },
        |row| Settings {
            retention: Retention {
                event_days: row.event_days,
                metrics_days: row.metrics_days,
            },
            url: blank(row.clickhouse_url),
            user: blank(row.clickhouse_user),
            database: blank(row.clickhouse_database),
            connected_at: row.connected_at,
        },
    ))
}

/// The saved connection, or `None` while none is saved.
pub async fn load(
    store: &Store,
    vault: Option<&Vault>,
) -> Result<Option<Conn>, ObservabilityError> {
    let saved = settings(store).await?;
    let Some(url) = saved.url else {
        return Ok(None);
    };
    let vault = vault.ok_or(ObservabilityError::NoVault)?;
    // No password kept is a login without one.
    let password = secrets::get(store.read(), vault, Secret::ClickHousePassword)
        .await?
        .unwrap_or_default();
    Ok(Some(Conn {
        url,
        user: saved.user.unwrap_or_default(),
        password,
        database: saved.database.unwrap_or_default(),
    }))
}

/// Keeps `conn`, replacing any saved. Pass a write transaction.
pub async fn save(
    tx: &mut Tx,
    vault: &Vault,
    conn: &Conn,
    now: OffsetDateTime,
) -> Result<(), ObservabilityError> {
    let at = now.unix_timestamp();
    secrets::put(
        &mut **tx,
        vault,
        Secret::ClickHousePassword,
        &conn.password,
        now,
    )
    .await?;
    sqlx::query!(
        "UPDATE observability SET clickhouse_url = ?, clickhouse_user = ?, clickhouse_database = ?,
           connected_at = ?, updated_at = ?
         WHERE id = 1",
        conn.url,
        conn.user,
        conn.database,
        at,
        at
    )
    .execute(&mut **tx)
    .await?;
    Ok(())
}

/// Forgets the saved connection and its password; retention stays. Pass a
/// write transaction.
pub async fn clear(tx: &mut Tx, now: OffsetDateTime) -> Result<(), ObservabilityError> {
    let at = now.unix_timestamp();
    secrets::delete(&mut **tx, Secret::ClickHousePassword).await?;
    sqlx::query!(
        "UPDATE observability SET clickhouse_url = NULL, clickhouse_user = NULL,
           clickhouse_database = NULL, connected_at = NULL, updated_at = ?
         WHERE id = 1",
        at
    )
    .execute(&mut **tx)
    .await?;
    Ok(())
}

/// Saves retention. Pass a write transaction.
pub async fn put_retention(
    tx: &mut Tx,
    retention: Retention,
    now: OffsetDateTime,
) -> Result<(), sqlx::Error> {
    let at = now.unix_timestamp();
    sqlx::query!(
        "UPDATE observability SET event_days = ?, metrics_days = ?, updated_at = ? WHERE id = 1",
        retention.event_days,
        retention.metrics_days,
        at
    )
    .execute(&mut **tx)
    .await
    .map(drop)
}
