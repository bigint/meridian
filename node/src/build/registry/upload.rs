use std::path::Path;
use std::time::Duration;

use reqwest::{Method, StatusCode, header};
use tokio_util::io::ReaderStream;

use super::{REQUEST_TIMEOUT, Registry, RegistryError, status_error};

const UPLOAD_TIMEOUT: Duration = Duration::from_mins(30);

impl Registry {
    pub(in crate::build) async fn has_blob(
        &self,
        repository: &str,
        digest: &str,
    ) -> Result<bool, RegistryError> {
        let url = self.url(&format!("{repository}/blobs/{digest}"))?;
        let response = self.send(Method::HEAD, &url).await?;
        match response.status() {
            StatusCode::OK => Ok(true),
            StatusCode::NOT_FOUND => Ok(false),
            _ => Err(status_error(Method::HEAD, url, response).await),
        }
    }

    pub(in crate::build) async fn upload_blob(
        &self,
        repository: &str,
        digest: &str,
        path: &Path,
        size: u64,
    ) -> Result<(), RegistryError> {
        let start = self.url(&format!("{repository}/blobs/uploads/"))?;
        let response = self.send(Method::POST, &start).await?;
        if response.status() != StatusCode::ACCEPTED {
            return Err(status_error(Method::POST, start, response).await);
        }
        let location = response
            .headers()
            .get(header::LOCATION)
            .and_then(|value| value.to_str().ok())
            .unwrap_or_default();
        let mut url = start
            .join(location)
            .map_err(|_| RegistryError::Address(location.to_owned()))?;
        url.query_pairs_mut().append_pair("digest", digest);

        let file = tokio::fs::File::open(path)
            .await
            .map_err(|source| RegistryError::Open {
                path: path.display().to_string(),
                source,
            })?;
        let response = self
            .client
            .put(url.clone())
            .timeout(UPLOAD_TIMEOUT)
            .header(header::CONTENT_TYPE, "application/octet-stream")
            .header(header::CONTENT_LENGTH, size)
            .body(reqwest::Body::wrap_stream(ReaderStream::new(file)))
            .send()
            .await
            .map_err(|source| RegistryError::Send {
                method: Method::PUT,
                url: url.to_string(),
                source,
            })?;
        if response.status() != StatusCode::CREATED {
            return Err(status_error(Method::PUT, url, response).await);
        }
        Ok(())
    }

    pub(in crate::build) async fn put_manifest(
        &self,
        repository: &str,
        reference: &str,
        media_type: &str,
        body: Vec<u8>,
    ) -> Result<(), RegistryError> {
        let url = self.url(&format!("{repository}/manifests/{reference}"))?;
        let response = self
            .client
            .put(url.clone())
            .timeout(REQUEST_TIMEOUT)
            .header(header::CONTENT_TYPE, media_type)
            .body(body)
            .send()
            .await
            .map_err(|source| RegistryError::Send {
                method: Method::PUT,
                url: url.to_string(),
                source,
            })?;
        if response.status() != StatusCode::CREATED {
            return Err(status_error(Method::PUT, url, response).await);
        }
        Ok(())
    }
}
