//! The GitHub App kept in Settings: made by hand on GitHub, its id and
//! private key pasted here, its key and the webhook secret Meridian gave it
//! sealed in the vault, and the process's GitHub client pointed at it.

use meridian_proto::runtime::report;
use sqlx::{PgConnection, PgExecutor};

use crate::config::Config;
use crate::githost::{AppInfo, AppKey, GitHub, GitHubConfig};
use crate::store::{self, Store};
use crate::vault::{Secret, Vault, secrets};

/// Where GitHub sends the App's webhook deliveries, under `MERIDIAN_URL`.
pub const WEBHOOK_PATH: &str = "/hooks/github";

#[derive(Debug, thiserror::Error)]
pub enum AppError {
    #[error("github app: keeping it needs MERIDIAN_SECRETS_KEY")]
    NoVault,
    #[error("github app")]
    Store(#[from] sqlx::Error),
    #[error("github app")]
    Secret(#[from] secrets::SecretError),
}

/// The App as Settings keeps it.
#[derive(Clone, Debug, sqlx::FromRow)]
pub struct AppRecord {
    pub app_id: i64,
    pub slug: String,
    pub name: String,
    pub html_url: String,
    /// The account that owns it.
    pub owner: String,
}

impl AppRecord {
    /// Where an account installs the App, picking its repositories.
    pub fn install_url(&self) -> String {
        format!("https://github.com/apps/{}/installations/new", self.slug)
    }
}

/// The App kept in Settings, if there is one.
pub async fn load(db: impl PgExecutor<'_>) -> Result<Option<AppRecord>, sqlx::Error> {
    sqlx::query_as::<_, AppRecord>(
        "SELECT app_id, slug, name, html_url, owner FROM github_app WHERE id = 1",
    )
    .fetch_optional(db)
    .await
}

/// Keeps the App `info` describes, with its key and webhook secret sealed,
/// in place of any before. Pass a write transaction.
pub async fn save(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    app_id: i64,
    info: &AppInfo,
    pem: &str,
    webhook_secret: &str,
) -> Result<(), AppError> {
    let vault = vault.ok_or(AppError::NoVault)?;
    let now = store::now();
    sqlx::query(
        "INSERT INTO github_app (id, app_id, slug, name, html_url, owner, created_at, updated_at)
           VALUES (1, $1, $2, $3, $4, $5, $6, $6)
         ON CONFLICT (id) DO UPDATE SET app_id = $1, slug = $2, name = $3, html_url = $4,
           owner = $5, updated_at = $6",
    )
    .bind(app_id)
    .bind(&info.slug)
    .bind(&info.name)
    .bind(&info.html_url)
    .bind(&info.owner.login)
    .bind(now)
    .execute(&mut *conn)
    .await?;
    secrets::put(&mut *conn, vault, Secret::GitHubAppKey, pem, now).await?;
    secrets::put(
        &mut *conn,
        vault,
        Secret::GitHubWebhook,
        webhook_secret,
        now,
    )
    .await?;
    Ok(())
}

/// Forgets the App, its key and its webhook secret. The App stays on
/// GitHub until someone deletes it there. Pass a write transaction.
pub async fn forget(conn: &mut PgConnection) -> Result<(), AppError> {
    sqlx::query("DELETE FROM github_app WHERE id = 1")
        .execute(&mut *conn)
        .await?;
    secrets::delete(&mut *conn, Secret::GitHubAppKey).await?;
    secrets::delete(&mut *conn, Secret::GitHubWebhook).await?;
    Ok(())
}

/// The App's id and key, when there is an App and the vault opens its key.
async fn key(store: &Store, vault: Option<&Vault>) -> Result<Option<AppKey>, String> {
    let Some(vault) = vault else { return Ok(None) };
    let Some(app) = load(store.read()).await.map_err(|e| report(&e))? else {
        return Ok(None);
    };
    let Some(pem) = secrets::get(store.read(), vault, Secret::GitHubAppKey)
        .await
        .map_err(|e| report(&e))?
    else {
        return Ok(None);
    };
    AppKey::from_pem(app.app_id, &pem)
        .map(Some)
        .map_err(|e| e.message)
}

/// Points `git` at the App kept in Settings, or at none. One whose key
/// can't be opened, such as after `MERIDIAN_SECRETS_KEY` changed, is logged
/// and passed over, so Meridian still starts and Settings can take another.
pub async fn use_app(store: &Store, vault: Option<&Vault>, git: &GitHub) {
    let app = match key(store, vault).await {
        Ok(app) => app,
        Err(err) => {
            tracing::error!(
                error = err,
                "open the GitHub App's key kept in Settings; paste it there again"
            );
            None
        }
    };
    tracing::info!(github_app = ?app.as_ref().map(|a| a.app_id), "Git host");
    git.set_config(GitHubConfig { app });
}

/// What GitHub signs the App's deliveries with, when there is one.
pub async fn webhook_secret(store: &Store, vault: Option<&Vault>) -> Option<String> {
    let vault = vault?;
    match secrets::get(store.read(), vault, Secret::GitHubWebhook).await {
        Ok(secret) => secret.filter(|s| !s.is_empty()),
        Err(err) => {
            tracing::error!(error = report(&err), "open the GitHub webhook secret");
            None
        }
    }
}

/// Where GitHub sends the App's deliveries: `MERIDIAN_URL`'s
/// `/hooks/github`.
pub fn webhook_url(config: &Config) -> String {
    config
        .url
        .join(WEBHOOK_PATH.trim_start_matches('/'))
        .map_or_else(|_| WEBHOOK_PATH.to_owned(), |u| u.to_string())
}
