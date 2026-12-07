use reqwest::{Method, StatusCode};
use serde::Deserialize;

use super::names::{check_repository, check_tag};
use super::{Registry, RegistryError, status_error};

const PAGE: usize = 1000;

impl Registry {
    pub(in crate::build) async fn repositories(
        &self,
        max: usize,
    ) -> Result<Vec<String>, RegistryError> {
        #[derive(Deserialize)]
        struct Catalog {
            #[serde(default)]
            repositories: Option<Vec<String>>,
        }
        let mut all: Vec<String> = Vec::new();
        loop {
            let mut url = self.url("_catalog")?;
            url.query_pairs_mut()
                .append_pair("n", &PAGE.to_string())
                .extend_pairs(all.last().map(|last| ("last", last.as_str())));
            let Some(page) = self.get_json::<Catalog>(url).await? else {
                return Ok(all);
            };
            let page = page.repositories.unwrap_or_default();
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

    pub(in crate::build) async fn tags(
        &self,
        repository: &str,
    ) -> Result<Vec<String>, RegistryError> {
        #[derive(Deserialize)]
        struct Tags {
            #[serde(default)]
            tags: Option<Vec<String>>,
        }
        check_repository(repository)?;
        let mut all: Vec<String> = Vec::new();
        loop {
            let mut url = self.url(&format!("{repository}/tags/list"))?;
            url.query_pairs_mut()
                .append_pair("n", &PAGE.to_string())
                .extend_pairs(all.last().map(|last| ("last", last.as_str())));
            let Some(page) = self.get_json::<Tags>(url).await? else {
                return Ok(all);
            };
            let page = page.tags.unwrap_or_default();
            let full = page.len() >= PAGE;
            let before = all.len();
            all.extend(page);
            if !full || all.len() == before {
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
        check_repository(repository)?;
        check_tag(tag)?;
        let url = self.url(&format!("{repository}/manifests/{tag}"))?;
        let response = self.send(Method::DELETE, &url).await?;
        match response.status() {
            StatusCode::ACCEPTED | StatusCode::OK => Ok(true),
            StatusCode::NOT_FOUND => Ok(false),
            _ => Err(status_error(Method::DELETE, url, response).await),
        }
    }
}
