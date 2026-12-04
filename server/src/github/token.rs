//! The personal access token: the one kept in Settings, sealed, and which
//! one the process's GitHub client uses.

use serde::Deserialize;

use crate::config::Config;
use crate::githost::{GitHub, GitHubConfig};
use crate::store::{self, Store};
use crate::vault::{self, Secret, Vault, secrets};

#[derive(Debug, thiserror::Error)]
pub enum GitHubError {
    /// GitHub couldn't be reached.
    #[error("GitHub didn't answer; try again in a minute")]
    NoAnswer,
    #[error("GitHub doesn't know this token")]
    UnknownToken,
    #[error("GitHub answered {0}")]
    Status(u16),
    #[error("GitHub's answer had no user")]
    NoUser,
    #[error("github: keeping the token needs MERIDIAN_SECRETS_KEY")]
    NoVault,
    #[error("github")]
    Secret(#[from] secrets::SecretError),
    #[error("github")]
    Store(#[from] sqlx::Error),
}

/// Asks GitHub whose `token` it is: their login, or an error a person can
/// read. `api_url` is GitHub's API, such as `https://api.github.com/`.
pub async fn check_token(
    http: &reqwest::Client,
    api_url: &str,
    token: &str,
) -> Result<String, GitHubError> {
    #[derive(Deserialize)]
    struct User {
        #[serde(default)]
        login: String,
    }
    let url = format!("{}/user", api_url.trim_end_matches('/'));
    let mut response = http
        .get(url)
        .header("Accept", "application/vnd.github+json")
        .bearer_auth(token)
        .send()
        .await
        .map_err(|_| GitHubError::NoAnswer)?;
    match response.status().as_u16() {
        200 => {}
        401 => return Err(GitHubError::UnknownToken),
        status => return Err(GitHubError::Status(status)),
    }
    // The user GitHub names: a small object, read no further than 1 MiB.
    let mut body = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(|_| GitHubError::NoAnswer)? {
        if body.len() + chunk.len() > 1 << 20 {
            return Err(GitHubError::NoUser);
        }
        body.extend_from_slice(&chunk);
    }
    match serde_json::from_slice::<User>(&body) {
        Ok(user) if !user.login.is_empty() => Ok(user.login),
        _ => Err(GitHubError::NoUser),
    }
}

/// Keeps `token` as the one in Settings.
pub async fn save_token(
    store: &Store,
    vault: Option<&Vault>,
    token: &str,
) -> Result<(), GitHubError> {
    let vault = vault.ok_or(GitHubError::NoVault)?;
    let mut tx = store.write().await?;
    secrets::put(&mut *tx, vault, Secret::GitHubToken, token, store::now()).await?;
    tx.commit().await?;
    Ok(())
}

/// The token kept in Settings: `None` when there is none, or no vault to
/// open it with.
pub async fn load_token(
    store: &Store,
    vault: Option<&Vault>,
) -> Result<Option<String>, GitHubError> {
    let Some(vault) = vault else { return Ok(None) };
    Ok(secrets::get(store.read(), vault, Secret::GitHubToken).await?)
}

/// Forgets the token kept in Settings.
pub async fn delete_token(store: &Store) -> Result<(), GitHubError> {
    let mut tx = store.write().await?;
    secrets::delete(&mut *tx, Secret::GitHubToken).await?;
    tx.commit().await?;
    Ok(())
}

/// Points `git` at the credentials Meridian has now: the token kept in
/// Settings, else the environment's `GITHUB_PAT`.
pub async fn use_github(
    store: &Store,
    vault: Option<&vault::Vault>,
    git: &GitHub,
    config: &Config,
) -> Result<(), GitHubError> {
    match load_token(store, vault).await? {
        Some(token) if !token.is_empty() => {
            git.set_config(GitHubConfig {
                token,
                api_url: config.github_api_url.clone(),
            });
            tracing::info!(github = "token", token = "settings", "Git host");
        }
        _ => {
            let from_env = GitHubConfig {
                token: config.github_token.clone(),
                api_url: config.github_api_url.clone(),
            };
            tracing::info!(github = from_env.mode().as_str(), "Git host");
            git.set_config(from_env);
        }
    }
    Ok(())
}
