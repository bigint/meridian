//! Image registries, read through the Docker Registry HTTP API v2: the
//! digest an image's tag names now. A deployment of an image service pins
//! its tag to that digest, so every node runs the same image, whenever it
//! pulls, and a rollback runs exactly what ran.
//!
//! Docker Hub, GHCR, ECR, GitLab and any registry that speaks v2 work: an
//! anonymous request first, and on a 401 the sign-in its challenge asks for,
//! a token from its realm or basic auth, with the service's credentials
//! when it has some for the image's registry ([`registry_host`]).
//!
//! A read is bounded: [`READ_TIMEOUT`] for all of it, a manifest of at
//! most [`MAX_MANIFEST`] and a sign-in's token answer of at most
//! [`MAX_TOKEN`], so a registry that is down or hostile fails it
//! fast rather than holding up a deploy or the poll of image tags.

use std::collections::HashMap;
use std::time::Duration;

use meridian_proto::node::RegistryAuth;
use meridian_proto::runtime::report;
use reqwest::header::{ACCEPT, HeaderMap, WWW_AUTHENTICATE};
use reqwest::{Client, Method, RequestBuilder, Response, StatusCode};
use serde::Deserialize;
use sha2::{Digest as _, Sha256};
use url::Url;

/// What a manifest request accepts: an index, which a multi-platform image
/// is, before a single manifest, as `docker pull` asks, so the digest is
/// the one every node's pull resolves to whatever its platform.
const MANIFESTS: &str = "application/vnd.oci.image.index.v1+json, \
    application/vnd.docker.distribution.manifest.list.v2+json, \
    application/vnd.oci.image.manifest.v1+json, \
    application/vnd.docker.distribution.manifest.v2+json";
/// The header a registry names a manifest's digest in.
const CONTENT_DIGEST: &str = "docker-content-digest";
/// Docker Hub, the registry of a reference that names none.
const DOCKER_HUB: &str = "docker.io";
/// Where Docker Hub's v2 API answers.
const DOCKER_HUB_API: &str = "registry-1.docker.io";
/// The largest manifest read, when a registry doesn't name its digest and
/// it is hashed instead.
const MAX_MANIFEST: usize = 4 << 20;
/// The largest token answer read from a sign-in's realm, which the
/// registry's challenge names: a token is a few kilobytes at most.
const MAX_TOKEN: usize = 64 << 10;
/// The longest a pin waits on a registry, every request it makes together:
/// a sign-in and a manifest from one that answers take a second or two.
const READ_TIMEOUT: Duration = Duration::from_secs(15);

/// A failed read, with a message written for people that never carries a
/// credential: the service's pages show it as it is.
#[derive(Clone, Debug, PartialEq, Eq, thiserror::Error)]
#[error("{message}")]
pub struct RegistryError {
    pub message: String,
    pub kind: RegistryErrorKind,
}

/// What kind of failure a [`RegistryError`] is.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum RegistryErrorKind {
    /// The registry has no such repository or tag.
    NotFound,
    /// The registry refused: the image is private and there are no
    /// credentials, or they are wrong.
    Denied,
    /// The registry didn't answer, or not as a registry does.
    Other,
}

/// An image reference's parts: `[host/]repository[:tag][@digest]`.
#[derive(Debug, PartialEq, Eq)]
struct Reference<'a> {
    /// The registry as the reference names it; [`DOCKER_HUB`] when none.
    host: &'a str,
    /// The repository on it, `library/` added for Docker Hub's own images.
    repository: String,
    /// `latest` when the reference names none.
    tag: &'a str,
    digest: Option<&'a str>,
}

impl<'a> Reference<'a> {
    /// Splits `image` as Docker does: the first part is a registry when it
    /// has a dot or a port, or is `localhost`; the tag follows the last `:`
    /// after the last `/`.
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

    /// The manifest's address on the registry's API, over HTTPS.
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

/// The registry `image` is pulled from, as credentials are kept for it: its
/// host, and port, in lower case, Docker Hub by any of its names as
/// `docker.io`. Credentials sign in only to an image whose registry this
/// is, as Docker binds a sign-in to its server address.
pub fn registry_host(image: &str) -> String {
    let host = Reference::parse(image).host.to_ascii_lowercase();
    if host == "index.docker.io" {
        DOCKER_HUB.to_owned()
    } else {
        host
    }
}

/// Whether `pinned` is `image` pinned by [`pin`]: `image` itself when it
/// already names a digest, else `image@sha256:…`.
pub fn pins(image: &str, pinned: &str) -> bool {
    if image.contains('@') {
        return pinned == image;
    }
    pinned
        .split_once('@')
        .is_some_and(|(named, digest)| named == image && digest.starts_with("sha256:"))
}

/// `image` with the digest its tag names now: `repo:tag@sha256:…`. An image
/// that already names a digest is pinned as it is, without asking. `auth`
/// signs in to a private registry: credentials for the image's
/// [`registry_host`], never another's. It fails after [`READ_TIMEOUT`].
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

/// One image's manifest, being read.
struct Read<'a> {
    client: &'a Client,
    image: &'a str,
    reference: &'a Reference<'a>,
    url: &'a Url,
}

/// How a request signs in.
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
    /// The manifest's digest: from a HEAD's `Docker-Content-Digest`, or,
    /// from a registry that doesn't name it, the SHA-256 of the manifest
    /// itself, which is what a digest is.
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

    /// Feeds `answer`'s body to `each` as it arrives, and gives up, failing
    /// with `too_large`, once it is past `max` bytes, or says it will be: a
    /// registry, or a realm its challenge names, can't make Meridian read
    /// more than that.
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

    /// The sign-in a 401's challenge asks for: basic auth with `auth`, or a
    /// pull token for the repository from the challenge's realm, which
    /// gives anonymous ones for public images.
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

    /// A manifest answer's status as an error, unless it is a success.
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

/// A token realm's answer: `token`, or OAuth's `access_token`.
#[derive(Deserialize)]
struct Token {
    #[serde(default)]
    token: String,
    #[serde(default)]
    access_token: String,
}

/// The digest an answer names, when it names one.
fn named_digest(headers: &HeaderMap) -> Option<String> {
    headers
        .get(CONTENT_DIGEST)
        .and_then(|v| v.to_str().ok())
        .filter(|d| d.starts_with("sha256:"))
        .map(str::to_owned)
}

/// The parameters of a challenge, `realm="…",service="…",scope="…"`, by
/// name; a quoted value may hold commas.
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
