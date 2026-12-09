use meridian_proto::runtime::report;
use sqlx::{PgConnection, PgExecutor};

use crate::config::Config;
use crate::githost::{AppInfo, AppKey, GitHub};
use crate::store::{self, Store};
use crate::vault::{Secret, Vault, secrets};

pub const WEBHOOK_PATH: &str = "/hooks/github";

#[derive(Debug, thiserror::Error)]
pub enum AppError {
    #[error("github app")]
    Store(#[from] sqlx::Error),
    #[error("github app")]
    Secret(#[from] secrets::SecretError),
}

#[derive(Clone, Debug, sqlx::FromRow)]
pub struct AppRecord {
    pub app_id: i64,
    pub slug: String,
    pub name: String,
    pub html_url: String,
    pub owner: String,
}

impl AppRecord {
    pub fn install_url(&self) -> String {
        format!("https://github.com/apps/{}/installations/new", self.slug)
    }
}

pub async fn load(db: impl PgExecutor<'_>) -> Result<Option<AppRecord>, sqlx::Error> {
    sqlx::query_as::<_, AppRecord>(
        "SELECT app_id, slug, name, html_url, owner FROM github_app WHERE id = 1",
    )
    .fetch_optional(db)
    .await
}

pub async fn save(
    conn: &mut PgConnection,
    vault: &Vault,
    app_id: i64,
    info: &AppInfo,
    pem: &str,
    webhook_secret: &str,
) -> Result<(), AppError> {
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

// The App stays on GitHub until someone deletes it there.
pub async fn forget(conn: &mut PgConnection) -> Result<(), AppError> {
    sqlx::query("DELETE FROM github_app WHERE id = 1")
        .execute(&mut *conn)
        .await?;
    secrets::delete(&mut *conn, Secret::GitHubAppKey).await?;
    secrets::delete(&mut *conn, Secret::GitHubWebhook).await?;
    Ok(())
}

async fn key(store: &Store, vault: &Vault) -> Result<Option<AppKey>, String> {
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

// A key that won't open (`MERIDIAN_SECRETS_KEY` changed) is logged and passed over, so Meridian still starts.
pub async fn use_app(store: &Store, vault: &Vault, git: &GitHub) {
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
    git.set_app(app);
}

/// How soon a replica takes up an App saved or forgotten on another.
const LOOK_EVERY: std::time::Duration = std::time::Duration::from_secs(15);

/// When the App was last saved; `None` while there is none.
async fn saved_at(store: &Store) -> Result<Option<time::OffsetDateTime>, sqlx::Error> {
    sqlx::query_scalar("SELECT updated_at FROM github_app WHERE id = 1")
        .fetch_optional(store.read())
        .await
}

/// Every replica holds the App's key in memory; this loads it again once another replica saves
/// or forgets the App.
pub fn spawn(state: &crate::api::AppState, tasks: &mut crate::tasks::Tasks) {
    let group = tasks.group("github app");
    let cancel = group.token();
    let state = state.clone();
    group.spawn(async move {
        let mut seen = saved_at(&state.store).await.ok();
        loop {
            tokio::select! {
                () = cancel.cancelled() => return,
                () = tokio::time::sleep(LOOK_EVERY) => {}
            }
            let now = match saved_at(&state.store).await {
                Ok(now) => now,
                Err(err) => {
                    tracing::warn!(error = report(&err), "look for a changed GitHub App");
                    continue;
                }
            };
            if seen != Some(now) {
                use_app(&state.store, &state.vault, &state.git).await;
                seen = Some(now);
            }
        }
    });
}

pub async fn webhook_secret(store: &Store, vault: &Vault) -> Option<String> {
    match secrets::get(store.read(), vault, Secret::GitHubWebhook).await {
        Ok(secret) => secret.filter(|s| !s.is_empty()),
        Err(err) => {
            tracing::error!(error = report(&err), "open the GitHub webhook secret");
            None
        }
    }
}

pub fn webhook_url(config: &Config) -> String {
    config
        .url
        .join(WEBHOOK_PATH.trim_start_matches('/'))
        .map_or_else(|_| WEBHOOK_PATH.to_owned(), |u| u.to_string())
}
