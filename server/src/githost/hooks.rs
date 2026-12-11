use reqwest::Method;
use serde::Deserialize;
use time::OffsetDateTime;

use super::app::{AppKey, As};
use super::{GitError, GitHub};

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
    pub fn delivered(&self) -> bool {
        (200..300).contains(&self.status_code)
    }
}

impl GitHub {
    pub async fn app_info(&self, key: &AppKey) -> Result<AppInfo, GitError> {
        let url = Self::endpoint(&["app"]);
        self.change_json(Method::GET, url, key.jwt()?, None)
            .await?
            .ok_or_else(|| GitError::other("GitHub answered with nothing."))
    }

    pub async fn set_webhook(&self, key: &AppKey, url: &str, secret: &str) -> Result<(), GitError> {
        let endpoint = Self::endpoint(&["app", "hook", "config"]);
        let body = serde_json::json!({
            "url": url,
            "secret": secret,
            "content_type": "json",
            "insecure_ssl": "0",
        });
        let _: Option<serde_json::Value> = self
            .change_json(Method::PATCH, endpoint, key.jwt()?, Some(&body))
            .await?;
        Ok(())
    }

    /// The pages stop at the first with none that new.
    pub async fn deliveries(&self, since: OffsetDateTime) -> Result<Vec<Delivery>, GitError> {
        let url = Self::endpoint(&["app", "hook", "deliveries"]);
        self.get_pages(url, As::App, |page: Vec<Delivery>| {
            page.into_iter()
                .filter(|d| d.delivered_at >= since)
                .collect()
        })
        .await
    }

    pub async fn redeliver(&self, delivery_id: i64) -> Result<(), GitError> {
        let url = Self::endpoint(&[
            "app",
            "hook",
            "deliveries",
            &delivery_id.to_string(),
            "attempts",
        ]);
        let _: Option<serde_json::Value> = self
            .change_json(Method::POST, url, self.app_key()?.jwt()?, None)
            .await?;
        Ok(())
    }
}
