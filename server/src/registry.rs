//! Pinning a tag to its digest makes every node, and a rollback, run the same image.

use std::collections::HashMap;
use std::time::Duration;

use meridian_proto::node::RegistryAuth;
use meridian_proto::runtime::report;
use reqwest::header::{ACCEPT, HeaderMap, WWW_AUTHENTICATE};
use reqwest::{Client, Method, RequestBuilder, Response, StatusCode};
use serde::Deserialize;
use sha2::{Digest as _, Sha256};
use url::Url;

// Index first, as `docker pull` asks, so the digest is the same on every platform.
const MANIFESTS: &str = "application/vnd.oci.image.index.v1+json, \
    application/vnd.docker.distribution.manifest.list.v2+json, \
    application/vnd.oci.image.manifest.v1+json, \
    application/vnd.docker.distribution.manifest.v2+json";
const CONTENT_DIGEST: &str = "docker-content-digest";
const DOCKER_HUB: &str = "docker.io";
const DOCKER_HUB_API: &str = "registry-1.docker.io";
const MAX_MANIFEST: usize = 4 << 20;
const MAX_TOKEN: usize = 64 << 10;
const READ_TIMEOUT: Duration = Duration::from_secs(15);

// Messages never carry a credential: the service's pages show them as they are.
#[derive(Clone, Debug, PartialEq, Eq, thiserror::Error)]
#[error("{message}")]
pub struct RegistryError {
    pub message: String,
    pub kind: RegistryErrorKind,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum RegistryErrorKind {
    NotFound,
    Denied,
    Other,
}

#[derive(Debug, PartialEq, Eq)]
struct Reference<'a> {
    host: &'a str,
    repository: String,
    tag: &'a str,
    digest: Option<&'a str>,
}

impl<'a> Reference<'a> {
    // As Docker does: the first part is a registry when it has a dot or a port, or is `localhost`.
    fn parse(image: &'a str) -> Self {
        let (rest, digest) = match image.split_once('@') {
            Some((rest, digest)) => (rest, Some(digest)),
            None => (image, None),
        };
        let slash = rest.rfind('/').map_or(0, |at| at + 1);
        let (name, tag) = match rest[slash..].rfind(':') {
            Some(colon) => (&rest[..slash + colon], &rest[slash + colon + 1..]),
            None => (rest, "latest"),
        };
        let (host, path) = match name.split_once('/') {
            Some((first, path)) if first.contains(['.', ':']) || first == "localhost" => {
                (first, path)
            }
            _ => (DOCKER_HUB, name),
        };
        let hub = matches!(host, DOCKER_HUB | "index.docker.io");
        let repository = if hub && !path.contains('/') {
            format!("library/{path}")
        } else {
            path.to_owned()
        };
        Self {
            host,
            repository,
            tag,
            digest,
        }
    }

    fn manifest_url(&self, image: &str) -> Result<Url, RegistryError> {
        let api = match self.host {
            DOCKER_HUB | "index.docker.io" => DOCKER_HUB_API,
            host => host,
        };
        Url::parse(&format!(
            "https://{api}/v2/{}/manifests/{}",
            self.repository, self.tag
        ))
        .map_err(|_| RegistryError {
            message: format!("{image} isn't an image reference Meridian can read"),
            kind: RegistryErrorKind::Other,
        })
    }
}

// Credentials sign in only to their own registry, as Docker binds a sign-in to its server.
pub fn registry_host(image: &str) -> String {
    let host = Reference::parse(image).host.to_ascii_lowercase();
    if host == "index.docker.io" {
        DOCKER_HUB.to_owned()
    } else {
        host
    }
}

pub fn pins(image: &str, pinned: &str) -> bool {
    if image.contains('@') {
        return pinned == image;
    }
    pinned
        .split_once('@')
        .is_some_and(|(named, digest)| named == image && digest.starts_with("sha256:"))
}

pub async fn pin(
    client: &Client,
    image: &str,
    auth: Option<&RegistryAuth>,
) -> Result<String, RegistryError> {
    let reference = Reference::parse(image);
    if reference.digest.is_some() {
        return Ok(image.to_owned());
    }
    let url = reference.manifest_url(image)?;
    let read = Read {
        client,
        image,
        reference: &reference,
        url: &url,
    };
    let digest = tokio::time::timeout(READ_TIMEOUT, read.digest(auth))
        .await
        .map_err(|_| {
            read.other(&format!(
                "it didn't answer within {} seconds",
                READ_TIMEOUT.as_secs()
            ))
        })??;
    Ok(format!("{image}@{digest}"))
}

struct Read<'a> {
    client: &'a Client,
    image: &'a str,
    reference: &'a Reference<'a>,
    url: &'a Url,
}

enum SignIn<'a> {
    None,
    Basic(&'a RegistryAuth),
    Bearer(String),
}

impl SignIn<'_> {
    fn apply(&self, request: RequestBuilder) -> RequestBuilder {
        match self {
            Self::None => request,
            Self::Basic(auth) => request.basic_auth(&auth.username, Some(&auth.password)),
            Self::Bearer(token) => request.bearer_auth(token),
        }
    }
}

impl Read<'_> {
    // Without a `Docker-Content-Digest`, the digest is the manifest's SHA-256.
    async fn digest(&self, auth: Option<&RegistryAuth>) -> Result<String, RegistryError> {
        let mut sign_in = SignIn::None;
        let mut head = self.send(Method::HEAD, &sign_in).await?;
        if head.status() == StatusCode::UNAUTHORIZED {
            sign_in = self.sign_in(head.headers(), auth).await?;
            head = self.send(Method::HEAD, &sign_in).await?;
        }
        self.check(head.status(), auth)?;
        if let Some(digest) = named_digest(head.headers()) {
            return Ok(digest);
        }
        let got = self.send(Method::GET, &sign_in).await?;
        self.check(got.status(), auth)?;
        if let Some(digest) = named_digest(got.headers()) {
            return Ok(digest);
        }
        // Hashed as it arrives: nothing of the manifest is ever held.
        let mut hash = Sha256::new();
        self.bounded(got, MAX_MANIFEST, "its manifest is too large", |chunk| {
            hash.update(chunk);
        })
        .await?;
        Ok(format!("sha256:{}", hex::encode(hash.finalize())))
    }

    // A hostile registry can't make Meridian read more than `max`.
    async fn bounded(
        &self,
        mut answer: Response,
        max: usize,
        too_large: &str,
        mut each: impl FnMut(&[u8]),
    ) -> Result<(), RegistryError> {
        if answer.content_length().is_some_and(|len| len > max as u64) {
            return Err(self.other(too_large));
        }
        let mut read = 0;
        while let Some(chunk) = answer.chunk().await.map_err(|err| self.unanswered(err))? {
            read += chunk.len();
            if read > max {
                return Err(self.other(too_large));
            }
            each(&chunk);
        }
        Ok(())
    }

    async fn send(&self, method: Method, sign_in: &SignIn<'_>) -> Result<Response, RegistryError> {
        sign_in
            .apply(
                self.client
                    .request(method, self.url.clone())
                    .header(ACCEPT, MANIFESTS),
            )
            .send()
            .await
            .map_err(|err| self.unanswered(err))
    }

    async fn sign_in<'a>(
        &self,
        headers: &HeaderMap,
        auth: Option<&'a RegistryAuth>,
    ) -> Result<SignIn<'a>, RegistryError> {
        let challenge = headers
            .get(WWW_AUTHENTICATE)
            .and_then(|v| v.to_str().ok())
            .unwrap_or_default();
        let (scheme, params) = challenge.split_once(' ').unwrap_or((challenge, ""));
        if scheme.eq_ignore_ascii_case("basic") {
            return auth.map(SignIn::Basic).ok_or_else(|| self.denied(None));
        }
        if !scheme.eq_ignore_ascii_case("bearer") {
            return Err(self.other("it asks for a sign-in Meridian doesn't know"));
        }
        let params = challenge_params(params);
        let mut realm = params
            .get("realm")
            .and_then(|realm| Url::parse(realm).ok())
            .filter(|realm| matches!(realm.scheme(), "https" | "http"))
            .ok_or_else(|| self.other("its sign-in names no realm"))?;
        {
            let mut query = realm.query_pairs_mut();
            if let Some(service) = params.get("service") {
                query.append_pair("service", service);
            }
            let scope = params
                .get("scope")
                .cloned()
                .unwrap_or_else(|| format!("repository:{}:pull", self.reference.repository));
            query.append_pair("scope", &scope);
        }
        let mut request = self.client.get(realm);
        if let Some(auth) = auth {
            request = request.basic_auth(&auth.username, Some(&auth.password));
        }
        let answer = request.send().await.map_err(|err| self.unanswered(err))?;
        if matches!(
            answer.status(),
            StatusCode::UNAUTHORIZED | StatusCode::FORBIDDEN
        ) {
            return Err(self.denied(auth));
        }
        if !answer.status().is_success() {
            return Err(self.other(&format!(
                "its sign-in answered {}",
                answer.status().as_u16()
            )));
        }
        let mut body = Vec::new();
        self.bounded(
            answer,
            MAX_TOKEN,
            "its sign-in's answer is too large",
            |chunk| {
                body.extend_from_slice(chunk);
            },
        )
        .await?;
        let token: Token =
            serde_json::from_slice(&body).map_err(|_| self.other("its sign-in gave no token"))?;
        let token = if token.token.is_empty() {
            token.access_token
        } else {
            token.token
        };
        if token.is_empty() {
            return Err(self.other("its sign-in gave no token"));
        }
        Ok(SignIn::Bearer(token))
    }

    fn check(&self, status: StatusCode, auth: Option<&RegistryAuth>) -> Result<(), RegistryError> {
        match status {
            s if s.is_success() => Ok(()),
            StatusCode::NOT_FOUND => Err(RegistryError {
                message: format!(
                    "{} has no {}: check the image's name and tag",
                    self.reference.host, self.image
                ),
                kind: RegistryErrorKind::NotFound,
            }),
            StatusCode::UNAUTHORIZED | StatusCode::FORBIDDEN => Err(self.denied(auth)),
            other => Err(self.other(&format!("it answered {}", other.as_u16()))),
        }
    }

    fn denied(&self, auth: Option<&RegistryAuth>) -> RegistryError {
        let host = self.reference.host;
        let message = match auth {
            Some(auth) => format!(
                "{host} refused {} to {:?}: check the registry credentials",
                self.image, auth.username
            ),
            None => format!(
                "{host} refused {} without credentials: if the image is private, give Meridian the registry's credentials",
                self.image
            ),
        };
        RegistryError {
            message,
            kind: RegistryErrorKind::Denied,
        }
    }

    fn other(&self, why: &str) -> RegistryError {
        RegistryError {
            message: format!(
                "{} couldn't say which image {} is: {why}",
                self.reference.host, self.image
            ),
            kind: RegistryErrorKind::Other,
        }
    }

    fn unanswered(&self, err: reqwest::Error) -> RegistryError {
        self.other(&report(&err.without_url()))
    }
}

#[derive(Deserialize)]
struct Token {
    #[serde(default)]
    token: String,
    #[serde(default)]
    access_token: String,
}

fn named_digest(headers: &HeaderMap) -> Option<String> {
    headers
        .get(CONTENT_DIGEST)
        .and_then(|v| v.to_str().ok())
        .filter(|d| d.starts_with("sha256:"))
        .map(str::to_owned)
}

// A quoted value may hold commas.
fn challenge_params(params: &str) -> HashMap<String, String> {
    let mut out = HashMap::new();
    let mut rest = params.trim();
    while let Some((name, after)) = rest.split_once('=') {
        let name = name.trim().trim_start_matches(',').trim().to_lowercase();
        let (value, next) = if let Some(quoted) = after.strip_prefix('"') {
            let end = quoted.find('"').unwrap_or(quoted.len());
            (&quoted[..end], quoted.get(end + 1..).unwrap_or_default())
        } else {
            let end = after.find(',').unwrap_or(after.len());
            (&after[..end], &after[end..])
        };
        out.insert(name, value.to_owned());
        rest = next.trim_start_matches(',').trim();
    }
    out
}
