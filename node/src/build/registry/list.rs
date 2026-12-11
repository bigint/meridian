use reqwest::{Method, StatusCode};
use serde::Deserialize;

use super::{Registry, RegistryError, status_error};

const PAGE: usize = 1000;

/// A page of the catalog or of a repository's tags.
#[derive(Deserialize)]
struct Page {
    repositories: Option<Vec<String>>,
    tags: Option<Vec<String>>,
}

impl Registry {
    pub(in crate::build) async fn repositories(
        &self,
        max: usize,
    ) -> Result<Vec<String>, RegistryError> {
        self.paged("_catalog", max).await
    }

    pub(in crate::build) async fn tags(
        &self,
        repository: &str,
    ) -> Result<Vec<String>, RegistryError> {
        self.paged(&format!("{repository}/tags/list"), usize::MAX)
            .await
    }

    /// Up to `max` names, `PAGE` at a time.
    async fn paged(&self, path: &str, max: usize) -> Result<Vec<String>, RegistryError> {
        let mut all: Vec<String> = Vec::new();
        loop {
            let mut url = self.url(path)?;
            url.query_pairs_mut()
                .append_pair("n", &PAGE.to_string())
                .extend_pairs(all.last().map(|last| ("last", last.as_str())));
            let Some(page) = self.get_json::<Page>(url).await? else {
                return Ok(all);
            };
            let page = page.repositories.or(page.tags).unwrap_or_default();
            let full = page.len() >= PAGE;
            let before = all.len();
            all.extend(page);
            all.truncate(max);
            // A page that adds nothing would ask for itself again.
            if !full || all.len() == max || all.len() == before {
                return Ok(all);
            }
        }
    }

    /// Only the tag, so a manifest another tag holds stays.
    pub(in crate::build) async fn delete_tag(
        &self,
        repository: &str,
        tag: &str,
    ) -> Result<bool, RegistryError> {
        let url = self.url(&format!("{repository}/manifests/{tag}"))?;
        let response = self.send(Method::DELETE, &url).await?;
        match response.status() {
            StatusCode::ACCEPTED | StatusCode::OK => Ok(true),
            StatusCode::NOT_FOUND => Ok(false),
            _ => Err(status_error(Method::DELETE, url, response).await),
        }
    }
}
