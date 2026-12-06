//! The App's own calls: what GitHub says the App is, where its webhook
//! sends and what it signs with, and the deliveries it made.

use reqwest::Method;
use serde::Deserialize;
use time::OffsetDateTime;

use super::app::{AppKey, As};
use super::{GitError, GitHub};

/// What GitHub says an App is.
#[derive(Debug, Deserialize)]
pub struct AppInfo {
    pub slug: String,
    pub name: String,
    pub html_url: String,
    pub owner: AppOwner,
}

#[derive(Debug, Deserialize)]
pub struct AppOwner {
    pub login: String,
}

/// One delivery of the App's webhook, as GitHub lists them.
#[derive(Clone, Debug, Deserialize)]
pub struct Delivery {
    pub id: i64,
    /// The same for every attempt at one event.
    pub guid: String,
    #[serde(with = "time::serde::rfc3339")]
    pub delivered_at: OffsetDateTime,
    #[serde(default)]
    pub status_code: u16,
    #[serde(default)]
    pub event: String,
}

impl Delivery {
    /// Whether Meridian took it.
    pub fn delivered(&self) -> bool {
        (200..300).contains(&self.status_code)
    }
}

/// The most deliveries read when looking for failed ones: GitHub keeps
/// them three days.
const MAX_DELIVERIES: usize = 1000;

impl GitHub {
    /// The App `key` signs for, as GitHub knows it: a key that isn't the
    /// App's, or an id that isn't it, is refused.
    pub async fn app_info(&self, key: &AppKey) -> Result<AppInfo, GitError> {
        let url = Self::endpoint(&["app"]);
        self.change_json_with(Method::GET, url, Some(key.jwt()?), None)
            .await?
            .ok_or_else(|| GitError::other("GitHub answered with nothing."))
    }

    /// Points the App's webhook, as `key` signs for it, at `url`, signed
    /// with `secret`.
    pub async fn set_webhook(&self, key: &AppKey, url: &str, secret: &str) -> Result<(), GitError> {
        let endpoint = Self::endpoint(&["app", "hook", "config"]);
        let body = serde_json::json!({
            "url": url,
            "secret": secret,
            "content_type": "json",
            "insecure_ssl": "0",
        });
        let _: Option<serde_json::Value> = self
            .change_json_with(Method::PATCH, endpoint, Some(key.jwt()?), Some(&body))
            .await?;
        Ok(())
    }

    /// The App's webhook deliveries since `since`, newest first.
    pub async fn deliveries(&self, since: OffsetDateTime) -> Result<Vec<Delivery>, GitError> {
        let mut url = Self::endpoint(&["app", "hook", "deliveries"]);
        url.query_pairs_mut().append_pair("per_page", "100");
        let mut out: Vec<Delivery> = Vec::new();
        let mut next = Some(url);
        while let Some(url) = next.take() {
            let (page, link): (Vec<Delivery>, _) = self.get_json(url.clone(), As::App).await?;
            let done = page.is_empty() || page.iter().any(|d| d.delivered_at < since);
            out.extend(page.into_iter().filter(|d| d.delivered_at >= since));
            if done || out.len() >= MAX_DELIVERIES {
                break;
            }
            next = link
                .as_deref()
                .and_then(super::send::next_page)
                .filter(|n| super::same_origin(n, &url));
        }
        Ok(out)
    }

    /// Asks GitHub to send a delivery again.
    pub async fn redeliver(&self, delivery_id: i64) -> Result<(), GitError> {
        let url = Self::endpoint(&[
            "app",
            "hook",
            "deliveries",
            &delivery_id.to_string(),
            "attempts",
        ]);
        let _: Option<serde_json::Value> =
            self.change_json(Method::POST, url, As::App, None).await?;
        Ok(())
    }
}
