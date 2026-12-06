//! The GitHub App kept in Settings: made from Meridian's manifest on
//! GitHub, its private key and webhook secret sealed in the vault, and the
//! process's GitHub client pointed at it.

use base64::Engine as _;
use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use hmac::{Hmac, KeyInit as _, Mac as _};
use meridian_proto::runtime::report;
use serde::{Deserialize, Serialize};
use sha2::Sha256;
use sqlx::{PgConnection, PgExecutor};
use time::OffsetDateTime;
use url::Url;

use crate::config::Config;
use crate::githost::{AppKey, GitHub, GitHubConfig, MadeApp};
use crate::store::{self, Store};
use crate::vault::{Secret, Vault, secrets};

type HmacSha256 = Hmac<Sha256>;

/// Where GitHub sends the App's webhook deliveries, under the address the
/// internet reaches Meridian at.
pub const WEBHOOK_PATH: &str = "/hooks/github";
/// Where GitHub sends the browser back to once it made the App, under
/// `MERIDIAN_URL`.
const CREATED_PATH: &str = "/settings/github/created";
/// How long a manifest's state is good for: GitHub's code lasts an hour.
const STATE_LIFETIME: time::Duration = time::Duration::hours(1);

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
    pub webhook_url: String,
}

impl AppRecord {
    /// Where an account installs the App, picking its repositories.
    pub fn install_url(&self) -> String {
        format!("https://github.com/apps/{}/installations/new", self.slug)
    }
}

/// The App kept in Settings, if one was made.
pub async fn load(db: impl PgExecutor<'_>) -> Result<Option<AppRecord>, sqlx::Error> {
    sqlx::query_as::<_, AppRecord>(
        "SELECT app_id, slug, name, html_url, owner, webhook_url FROM github_app WHERE id = 1",
    )
    .fetch_optional(db)
    .await
}

/// Keeps the App GitHub made, its key and webhook secret sealed, in place
/// of any before. Pass a write transaction.
pub async fn save(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    made: &MadeApp,
    webhook_url: &str,
) -> Result<(), AppError> {
    let vault = vault.ok_or(AppError::NoVault)?;
    let now = store::now();
    sqlx::query(
        "INSERT INTO github_app (id, app_id, slug, name, html_url, owner, webhook_url, created_at, updated_at)
           VALUES (1, $1, $2, $3, $4, $5, $6, $7, $7)
         ON CONFLICT (id) DO UPDATE SET app_id = $1, slug = $2, name = $3, html_url = $4,
           owner = $5, webhook_url = $6, created_at = $7, updated_at = $7",
    )
    .bind(made.id)
    .bind(&made.slug)
    .bind(&made.name)
    .bind(&made.html_url)
    .bind(&made.owner.login)
    .bind(webhook_url)
    .bind(now)
    .execute(&mut *conn)
    .await?;
    secrets::put(&mut *conn, vault, Secret::GitHubAppKey, &made.pem, now).await?;
    match made.webhook_secret.as_deref().filter(|s| !s.is_empty()) {
        Some(secret) => {
            secrets::put(&mut *conn, vault, Secret::GitHubWebhook, secret, now).await?;
        }
        None => {
            secrets::delete(&mut *conn, Secret::GitHubWebhook).await?;
        }
    }
    Ok(())
}

/// Records where the App's webhook sends now. Pass a write transaction.
pub async fn set_webhook_url(conn: &mut PgConnection, url: &str) -> Result<(), sqlx::Error> {
    sqlx::query("UPDATE github_app SET webhook_url = $1, updated_at = $2 WHERE id = 1")
        .bind(url)
        .bind(store::now())
        .execute(conn)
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
/// and passed over, so Meridian still starts and Settings can make another.
pub async fn use_app(store: &Store, vault: Option<&Vault>, git: &GitHub) {
    let app = match key(store, vault).await {
        Ok(app) => app,
        Err(err) => {
            tracing::error!(
                error = err,
                "open the GitHub App's key kept in Settings; make the App again there"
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

/// Where GitHub would send the App's deliveries if Meridian's own address
/// were the one the internet reaches.
pub fn default_webhook_url(config: &Config) -> String {
    config
        .url
        .join(WEBHOOK_PATH.trim_start_matches('/'))
        .map_or_else(|_| WEBHOOK_PATH.to_owned(), |u| u.to_string())
}

/// Checks an address for the App's webhook: HTTPS, with a host, no
/// credentials or fragment. Gives it as GitHub will be told it.
pub fn check_webhook_url(raw: &str) -> Result<String, &'static str> {
    let url = Url::parse(raw.trim())
        .map_err(|_| "isn't an address, such as https://meridian.example.com/hooks/github")?;
    if url.scheme() != "https" {
        return Err("must be HTTPS: GitHub sends its deliveries over HTTPS");
    }
    if url.host_str().is_none_or(str::is_empty) {
        return Err("needs a host");
    }
    if !url.username().is_empty() || url.password().is_some() || url.fragment().is_some() {
        return Err("can't carry a user, password or fragment");
    }
    Ok(url.to_string())
}

/// What a manifest's `state` carries through GitHub: where the webhook
/// sends, and until when the state is good.
#[derive(Serialize, Deserialize)]
struct State {
    webhook_url: String,
    until: i64,
    nonce: String,
}

/// The form a browser posts to GitHub to make the App: where it posts, the
/// manifest, and the state GitHub sends back with the code.
pub struct ManifestForm {
    pub action: String,
    pub manifest: String,
    pub state: String,
}

/// The form that makes the App for `org`, or for the person signed in to
/// GitHub when none, with its webhook sending to `webhook_url`.
pub fn manifest(config: &Config, org: Option<&str>, webhook_url: &str) -> ManifestForm {
    let host = config.url.host_str().unwrap_or("meridian");
    let label = host.split('.').next().unwrap_or(host);
    let mut name = format!("Meridian {label}");
    name.truncate(34);
    let redirect = config
        .url
        .join(CREATED_PATH.trim_start_matches('/'))
        .map_or_else(|_| String::new(), String::from);
    let settings = config
        .url
        .join("settings/github")
        .map_or_else(|_| String::new(), String::from);
    let manifest = serde_json::json!({
        "name": name,
        "url": config.url.as_str(),
        "hook_attributes": { "url": webhook_url, "active": true },
        "redirect_url": redirect,
        "setup_url": settings,
        "setup_on_update": true,
        "public": false,
        "default_permissions": { "contents": "read", "metadata": "read" },
        "default_events": ["push"],
    });
    let mut nonce = [0u8; 16];
    rand::fill(&mut nonce);
    let state = State {
        webhook_url: webhook_url.to_owned(),
        until: (OffsetDateTime::now_utc() + STATE_LIFETIME).unix_timestamp(),
        nonce: hex::encode(nonce),
    };
    let action = match org {
        Some(org) => format!("https://github.com/organizations/{org}/settings/apps/new"),
        None => "https://github.com/settings/apps/new".to_owned(),
    };
    ManifestForm {
        action,
        manifest: manifest.to_string(),
        state: sign_state(&config.secret_key, &state),
    }
}

/// The webhook address a manifest's `state` carries, when Meridian signed
/// it and it is still good.
pub fn read_state(secret_key: &str, state: &str) -> Option<String> {
    let (body, mac) = state.split_once('.')?;
    let mac = URL_SAFE_NO_PAD.decode(mac).ok()?;
    state_mac(secret_key, body).ok()?.verify_slice(&mac).ok()?;
    let state: State = serde_json::from_slice(&URL_SAFE_NO_PAD.decode(body).ok()?).ok()?;
    (state.until > OffsetDateTime::now_utc().unix_timestamp()).then_some(state.webhook_url)
}

fn sign_state(secret_key: &str, state: &State) -> String {
    let body = URL_SAFE_NO_PAD.encode(serde_json::to_vec(state).unwrap_or_default());
    let mac = state_mac(secret_key, &body).map_or_else(
        |_| String::new(),
        |m| URL_SAFE_NO_PAD.encode(m.finalize().into_bytes()),
    );
    format!("{body}.{mac}")
}

/// The MAC over a state's body, under `MERIDIAN_SECRET_KEY` and a label of
/// its own, so it is never another MAC Meridian makes with that key.
fn state_mac(secret_key: &str, body: &str) -> Result<HmacSha256, hmac::digest::InvalidLength> {
    let mut mac = HmacSha256::new_from_slice(secret_key.as_bytes())?;
    mac.update(b"meridian github app manifest state\0");
    mac.update(body.as_bytes());
    Ok(mac)
}
