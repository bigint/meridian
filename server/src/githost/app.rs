//! The GitHub App Meridian reads repositories as: its key, the JWTs it
//! signs with it, the installations it has, and each installation's
//! short-lived token.
//!
//! A call about a repository goes as the installation on the repository's
//! owner, with a token GitHub gives for an hour and Meridian renews a few
//! minutes before it ends. A call about the App itself (its installations,
//! its webhook) goes with a JWT signed by the App's key.

use std::collections::HashMap;
use std::sync::Arc;
use std::time::{Duration, Instant};

use aws_lc_rs::rand::SystemRandom;
use aws_lc_rs::signature::{RSA_PKCS1_SHA256, RsaKeyPair};
use base64::Engine as _;
use base64::engine::general_purpose::{STANDARD, URL_SAFE_NO_PAD};
use reqwest::Method;
use serde::Deserialize;
use time::OffsetDateTime;

use super::{GitError, GitErrorKind, GitHub};

/// How long before an installation token ends Meridian asks for a new one.
const RENEW_BEFORE: time::Duration = time::Duration::minutes(5);
/// The least time between two listings of the installations made because
/// an owner had none: a repository of an owner the App isn't on doesn't
/// ask GitHub every time.
const RELIST_AFTER: Duration = Duration::from_secs(30);

/// The App's id and its private key.
#[derive(Clone)]
pub struct AppKey {
    pub app_id: i64,
    key: Arc<RsaKeyPair>,
}

// By hand: the key never reaches a log line.
impl std::fmt::Debug for AppKey {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("AppKey")
            .field("app_id", &self.app_id)
            .finish_non_exhaustive()
    }
}

impl PartialEq for AppKey {
    fn eq(&self, other: &Self) -> bool {
        self.app_id == other.app_id && Arc::ptr_eq(&self.key, &other.key)
    }
}

impl Eq for AppKey {}

impl AppKey {
    /// The App's key from the PEM GitHub gave: PKCS#1 (`BEGIN RSA PRIVATE
    /// KEY`), as GitHub makes them, or PKCS#8 (`BEGIN PRIVATE KEY`).
    pub fn from_pem(app_id: i64, pem: &str) -> Result<Self, GitError> {
        let pkcs8 = pem.contains("BEGIN PRIVATE KEY");
        let body: String = pem
            .lines()
            .map(str::trim)
            .filter(|line| !line.is_empty() && !line.starts_with("-----"))
            .collect();
        let der = STANDARD
            .decode(body)
            .map_err(|_| GitError::other("The GitHub App's private key isn't PEM."))?;
        let key = if pkcs8 {
            RsaKeyPair::from_pkcs8(&der)
        } else {
            RsaKeyPair::from_der(&der)
        }
        .map_err(|_| GitError::other("The GitHub App's private key isn't an RSA key."))?;
        Ok(Self {
            app_id,
            key: Arc::new(key),
        })
    }

    /// A JWT for the App, good for nine minutes: issued a minute ago, for
    /// clocks a little apart, and under GitHub's ten.
    pub fn jwt(&self) -> Result<String, GitError> {
        let now = OffsetDateTime::now_utc().unix_timestamp();
        let header = URL_SAFE_NO_PAD.encode(br#"{"alg":"RS256","typ":"JWT"}"#);
        let claims = serde_json::json!({
            "iat": now - 60,
            "exp": now + 540,
            "iss": self.app_id.to_string(),
        });
        let claims = URL_SAFE_NO_PAD.encode(claims.to_string());
        let signed = format!("{header}.{claims}");
        let mut signature = vec![0; self.key.public_modulus_len()];
        self.key
            .sign(
                &RSA_PKCS1_SHA256,
                &SystemRandom::new(),
                signed.as_bytes(),
                &mut signature,
            )
            .map_err(|_| GitError::other("Signing the GitHub App's JWT failed."))?;
        Ok(format!("{signed}.{}", URL_SAFE_NO_PAD.encode(signature)))
    }
}

/// An account the App is installed on.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Installation {
    pub id: i64,
    /// The user or organization, as GitHub spells it.
    pub account: String,
    /// Its settings page on GitHub, where repositories are picked.
    pub html_url: String,
    /// `all` or `selected`.
    pub repository_selection: String,
}

/// The installations, by owner, and their tokens.
#[derive(Debug, Default)]
pub(super) struct Installs {
    /// By account, lowercase.
    by_owner: HashMap<String, Installation>,
    listed_at: Option<Instant>,
    /// By installation id: the token and when it ends.
    tokens: HashMap<i64, (String, OffsetDateTime)>,
}

/// Who a call goes as.
#[derive(Clone, Copy, Debug)]
pub(super) enum As<'a> {
    /// The App, with a JWT.
    App,
    /// The installation on a repository's owner.
    Owner(&'a str),
    /// An installation, by id.
    Installation(i64),
    /// No one: a call GitHub answers without credentials.
    Nobody,
}

impl As<'_> {
    /// What the ETag cache keys this caller's answers by: two installations
    /// read the same URL (`/installation/repositories`) and get different
    /// answers.
    pub(super) fn cache_key(self) -> String {
        match self {
            Self::App => "app".to_owned(),
            Self::Owner(owner) => format!("owner:{}", owner.to_lowercase()),
            Self::Installation(id) => format!("installation:{id}"),
            Self::Nobody => "nobody".to_owned(),
        }
    }
}

/// What GitHub says an installation is.
#[derive(Deserialize)]
struct Listed {
    id: i64,
    account: Option<Account>,
    #[serde(default)]
    html_url: String,
    #[serde(default)]
    repository_selection: String,
}

#[derive(Deserialize)]
struct Account {
    login: String,
}

/// An installation token as GitHub gives it.
#[derive(Deserialize)]
struct Token {
    token: String,
    #[serde(with = "time::serde::rfc3339")]
    expires_at: OffsetDateTime,
}

impl GitHub {
    /// The App's key, or that there is no App yet.
    pub(super) fn app_key(&self) -> Result<AppKey, GitError> {
        self.config().app.ok_or_else(|| GitError {
            message: super::NOT_CONNECTED.to_owned(),
            kind: GitErrorKind::Other,
        })
    }

    /// The `Authorization` a call as `who` carries; `None` for no one.
    pub(super) async fn bearer(&self, who: As<'_>) -> Result<Option<String>, GitError> {
        match who {
            As::Nobody => Ok(None),
            As::App => Ok(Some(self.app_key()?.jwt()?)),
            As::Installation(id) => Ok(Some(self.install_token(id).await?)),
            As::Owner(owner) => {
                // Boxed: listing the installations sends as the App, through
                // here again.
                let id = Box::pin(self.installation_for(owner)).await?.id;
                Ok(Some(self.install_token(id).await?))
            }
        }
    }

    /// The accounts the App is installed on, asked of GitHub now, by
    /// account.
    pub async fn installations(&self) -> Result<Vec<Installation>, GitError> {
        let mut url = Self::endpoint(&["app", "installations"]);
        url.query_pairs_mut().append_pair("per_page", "100");
        let listed: Vec<Listed> = self.get_pages(url, As::App).await?;
        let mut installs: Vec<Installation> = listed
            .into_iter()
            .filter_map(|l| {
                Some(Installation {
                    id: l.id,
                    account: l.account?.login,
                    html_url: l.html_url,
                    repository_selection: l.repository_selection,
                })
            })
            .collect();
        installs.sort_by_key(|i| i.account.to_lowercase());
        if let Ok(mut known) = self.inner.installs.lock() {
            known.by_owner = installs
                .iter()
                .map(|i| (i.account.to_lowercase(), i.clone()))
                .collect();
            known.listed_at = Some(Instant::now());
            known
                .tokens
                .retain(|id, _| installs.iter().any(|i| i.id == *id));
        }
        Ok(installs)
    }

    /// Forgets the installations and their tokens, as after GitHub says
    /// one was added, changed or removed: the next call lists them again.
    pub fn forget_installations(&self) {
        if let Ok(mut known) = self.inner.installs.lock() {
            *known = Installs::default();
        }
    }

    /// The installation on `owner`, listing them again when none is known
    /// and the last listing is old enough.
    async fn installation_for(&self, owner: &str) -> Result<Installation, GitError> {
        let key = owner.to_lowercase();
        let (found, fresh) = self.inner.installs.lock().map_or((None, false), |known| {
            (
                known.by_owner.get(&key).cloned(),
                known
                    .listed_at
                    .is_some_and(|at| at.elapsed() < RELIST_AFTER),
            )
        });
        if let Some(found) = found {
            return Ok(found);
        }
        if !fresh {
            let installs = self.installations().await?;
            if let Some(found) = installs
                .into_iter()
                .find(|i| i.account.to_lowercase() == key)
            {
                return Ok(found);
            }
        }
        Err(GitError {
            message: format!(
                "The GitHub App isn't installed on {owner}: install it from Settings → GitHub."
            ),
            kind: GitErrorKind::NotFound,
        })
    }

    /// The installation's token, kept until a few minutes before it ends.
    async fn install_token(&self, id: i64) -> Result<String, GitError> {
        let now = OffsetDateTime::now_utc();
        let kept = self
            .inner
            .installs
            .lock()
            .ok()
            .and_then(|known| known.tokens.get(&id).cloned())
            .filter(|(_, ends)| *ends - RENEW_BEFORE > now);
        if let Some((token, _)) = kept {
            return Ok(token);
        }
        let url = Self::endpoint(&["app", "installations", &id.to_string(), "access_tokens"]);
        let jwt = self.app_key()?.jwt()?;
        let token: Token = self
            .change_json_with(Method::POST, url, Some(jwt), None)
            .await?
            .ok_or_else(|| GitError::other("GitHub gave no installation token."))?;
        if let Ok(mut known) = self.inner.installs.lock() {
            known
                .tokens
                .insert(id, (token.token.clone(), token.expires_at));
        }
        Ok(token.token)
    }
}
