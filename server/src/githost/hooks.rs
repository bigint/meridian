//! The App's own calls: turning a manifest GitHub made an App from into
//! its credentials, where its webhook sends, and the deliveries it made.

use reqwest::Method;
use serde::Deserialize;
use time::OffsetDateTime;

use super::app::As;
use super::{GitError, GitHub};

/// An App GitHub made from Meridian's manifest, with what only this answer
/// ever carries: its private key and webhook secret.
#[derive(Deserialize)]
pub struct MadeApp {
    pub id: i64,
    pub slug: String,
    pub name: String,
    pub html_url: String,
    pub owner: MadeOwner,
    pub pem: String,
    #[serde(default)]
    pub webhook_secret: Option<String>,
}

// By hand: the key and secret never reach a log line.
impl std::fmt::Debug for MadeApp {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("MadeApp")
            .field("id", &self.id)
            .field("slug", &self.slug)
            .finish_non_exhaustive()
    }
}

#[derive(Debug, Deserialize)]
pub struct MadeOwner {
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
    /// The App GitHub made from Meridian's manifest, for the `code` it sent
    /// back. The code works once, within an hour.
    pub async fn convert_manifest(&self, code: &str) -> Result<MadeApp, GitError> {
        let url = Self::endpoint(&["app-manifests", code, "conversions"]);
        self.change_json(Method::POST, url, As::Nobody, None)
            .await?
            .ok_or_else(|| GitError::other("GitHub answered the manifest with nothing."))
    }

    /// Points the App's webhook at `url`.
    pub async fn set_webhook_url(&self, url: &str) -> Result<(), GitError> {
        let endpoint = Self::endpoint(&["app", "hook", "config"]);
        let body = serde_json::json!({
            "url": url,
            "content_type": "json",
            "insecure_ssl": "0",
        });
        let _: Option<serde_json::Value> = self
            .change_json(Method::PATCH, endpoint, As::App, Some(&body))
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
