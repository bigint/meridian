//! A service's source repository on GitHub, read through its API as the
//! GitHub App, never by cloning: a branch's newest commit, the files a push
//! changed, a tarball of a commit, and the repositories and branches there
//! are to pick from; and the App's own calls (its installations, its
//! webhook and the deliveries it made).
//!
//! One client per process, so a hold after GitHub says "too many requests"
//! applies to every call, installation tokens are kept until they near
//! their end, and answers are cached by ETag.
//!
//! Interface others use: [`GitHub::set_config`] and [`GitHub::config`]
//! (`github::use_app` points it at the App kept in Settings).

mod app;
mod cache;
mod hold;
mod hooks;
mod send;

use std::sync::{Arc, Mutex, RwLock};

use meridian_proto::runtime::report;
use serde::Deserialize;
use url::Url;

pub use self::app::AppKey;
use self::app::{As, Installs};
use self::cache::Cache;
use self::hold::Hold;
pub use self::hooks::{Delivery, MadeApp};
use self::send::Clients;

/// GitHub's API.
pub const API_URL: &str = "https://api.github.com/";

/// What every call says when there is no App.
const NOT_CONNECTED: &str = "GitHub isn't connected: create the GitHub App in Settings → GitHub";

/// How Meridian reaches GitHub: the App, once made.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct GitHubConfig {
    pub app: Option<AppKey>,
}

/// The process's GitHub client. Cloning it is cheap: clones share the
/// configuration, the rate-limit hold and the cache.
#[derive(Clone, Debug)]
pub struct GitHub {
    inner: Arc<Inner>,
}

#[derive(Debug)]
struct Inner {
    config: RwLock<GitHubConfig>,
    // Plain locks: each is held for a few field reads or writes, never across
    // an await.
    hold: Mutex<Hold>,
    cache: Mutex<Cache>,
    installs: Mutex<Installs>,
    /// `None` when the HTTP clients couldn't be made; every call then says
    /// so.
    clients: Option<Clients>,
}

/// A failed call, with a message written for people that never carries a
/// credential: the project's page shows it as it is.
#[derive(Clone, Debug, PartialEq, Eq, thiserror::Error)]
#[error("{message}")]
pub struct GitError {
    pub message: String,
    pub kind: GitErrorKind,
}

/// What kind of failure a [`GitError`] is, where it matters.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum GitErrorKind {
    Other,
    /// The repository, branch or commit isn't there, or the App may not
    /// read it.
    NotFound,
    /// GitHub's rate limit is used up; nothing is sent until it resets.
    RateLimited,
}

impl GitError {
    fn other(message: impl Into<String>) -> Self {
        Self {
            message: message.into(),
            kind: GitErrorKind::Other,
        }
    }

    /// A source that names no repository and branch to read.
    pub fn no_branch() -> Self {
        Self {
            message: "The service builds no repository branch.".to_owned(),
            kind: GitErrorKind::NotFound,
        }
    }
}

/// A repository Meridian can read, for picking a service's source.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct RepoInfo {
    pub full_name: String,
    pub default_branch: String,
    pub private: bool,
}

/// A branch's newest commit.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Commit {
    pub sha: String,
    pub message: String,
}

/// The most pages a listing reads: 100 entries a page.
const MAX_PAGES: usize = 10;
/// The most changed files GitHub lists in a comparison: one that lists
/// this many may have left some out.
const MAX_COMPARED_FILES: usize = 300;

impl GitHub {
    pub fn new(config: GitHubConfig) -> Self {
        let clients = Clients::new()
            .inspect_err(|err| {
                tracing::error!(error = report(err), "make the GitHub client");
            })
            .ok();
        Self {
            inner: Arc::new(Inner {
                config: RwLock::new(config),
                hold: Mutex::new(Hold::default()),
                cache: Mutex::new(Cache::default()),
                installs: Mutex::new(Installs::default()),
                clients,
            }),
        }
    }

    /// Points the client at other credentials, such as an App just made in
    /// Settings: later calls use them, and the installations of the App
    /// before are forgotten.
    pub fn set_config(&self, config: GitHubConfig) {
        if let Ok(mut current) = self.inner.config.write() {
            *current = config;
        }
        self.forget_installations();
    }

    /// The credentials in use.
    pub fn config(&self) -> GitHubConfig {
        self.inner
            .config
            .read()
            .map_or_else(|_| GitHubConfig::default(), |c| c.clone())
    }

    /// The newest commit on `branch` of `repo` (`owner/name`), with its
    /// message, from one answer.
    pub async fn head(&self, repo: &str, branch: &str) -> Result<Commit, GitError> {
        #[derive(Deserialize)]
        struct Branch {
            commit: BranchCommit,
        }
        #[derive(Deserialize)]
        struct BranchCommit {
            sha: String,
            commit: Details,
        }
        #[derive(Deserialize)]
        struct Details {
            #[serde(default)]
            message: String,
        }
        let (owner, name) = split_repo(repo)?;
        let url = Self::endpoint(&["repos", owner, name, "branches", branch]);
        let (branch, _): (Branch, _) = self.get_json(url, As::Owner(owner)).await?;
        Ok(Commit {
            sha: branch.commit.sha,
            message: branch.commit.commit.message,
        })
    }

    /// The files changed between commits `base` and `head` of `repo`
    /// (`owner/name`), paths from its root, a renamed file under both its
    /// names; `None` when there are more than GitHub lists.
    pub async fn changed_files(
        &self,
        repo: &str,
        base: &str,
        head: &str,
    ) -> Result<Option<Vec<String>>, GitError> {
        #[derive(Deserialize)]
        struct Comparison {
            #[serde(default)]
            files: Vec<File>,
        }
        #[derive(Deserialize)]
        struct File {
            filename: String,
            #[serde(default)]
            previous_filename: Option<String>,
        }
        let (owner, name) = split_repo(repo)?;
        let mut url =
            Self::endpoint(&["repos", owner, name, "compare", &format!("{base}...{head}")]);
        // The files are on the first page whatever its size; one commit a
        // page keeps the answer small.
        url.query_pairs_mut().append_pair("per_page", "1");
        let (comparison, _): (Comparison, _) = self.get_json(url, As::Owner(owner)).await?;
        if comparison.files.len() >= MAX_COMPARED_FILES {
            return Ok(None);
        }
        Ok(Some(
            comparison
                .files
                .into_iter()
                .flat_map(|f| std::iter::once(f.filename).chain(f.previous_filename))
                .collect(),
        ))
    }

    /// The repositories the App can read on every account it is installed
    /// on, by name, at most 1,000 an account.
    pub async fn repos(&self) -> Result<Vec<RepoInfo>, GitError> {
        #[derive(Deserialize)]
        struct Page {
            #[serde(default)]
            repositories: Vec<Listed>,
        }
        #[derive(Deserialize)]
        struct Listed {
            full_name: String,
            #[serde(default)]
            default_branch: String,
            #[serde(default)]
            private: bool,
        }
        let mut repos = Vec::new();
        for install in self.installations().await? {
            let who = As::Installation(install.id);
            let mut next = Some(Self::endpoint(&["installation", "repositories"]));
            if let Some(url) = next.as_mut() {
                url.query_pairs_mut().append_pair("per_page", "100");
            }
            for _ in 0..MAX_PAGES {
                let Some(url) = next.take() else { break };
                let (page, link): (Page, _) = self.get_json(url.clone(), who).await?;
                repos.extend(page.repositories.into_iter().map(|r| RepoInfo {
                    full_name: r.full_name,
                    default_branch: r.default_branch,
                    private: r.private,
                }));
                next = link
                    .as_deref()
                    .and_then(send::next_page)
                    .filter(|n| same_origin(n, &url));
            }
        }
        repos.sort_by(|a, b| a.full_name.cmp(&b.full_name));
        Ok(repos)
    }

    /// The branches of `repo` (`owner/name`), at most 1,000.
    pub async fn branches(&self, repo: &str) -> Result<Vec<String>, GitError> {
        #[derive(Deserialize)]
        struct Listed {
            name: String,
        }
        let (owner, name) = split_repo(repo)?;
        let mut url = Self::endpoint(&["repos", owner, name, "branches"]);
        url.query_pairs_mut().append_pair("per_page", "100");
        let listed: Vec<Listed> = self.get_pages(url, As::Owner(owner)).await?;
        Ok(listed.into_iter().map(|b| b.name).collect())
    }

    /// `segments` under [`API_URL`].
    fn endpoint(segments: &[&str]) -> Url {
        let mut url = Url::parse(API_URL).expect("API_URL is a URL");
        url.path_segments_mut()
            .expect("API_URL can have paths under it")
            .pop_if_empty()
            .extend(segments);
        url
    }

    /// Every page of a listing from `url`, following each answer's next
    /// link, up to [`MAX_PAGES`].
    async fn get_pages<T: serde::de::DeserializeOwned>(
        &self,
        url: Url,
        who: As<'_>,
    ) -> Result<Vec<T>, GitError> {
        let mut out = Vec::new();
        let mut next = Some(url);
        for _ in 0..MAX_PAGES {
            let Some(url) = next.take() else { break };
            let (page, link): (Vec<T>, _) = self.get_json(url.clone(), who).await?;
            out.extend(page);
            next = link
                .as_deref()
                .and_then(send::next_page)
                .filter(|n| same_origin(n, &url));
        }
        Ok(out)
    }
}

/// `owner` and `name` of `owner/name`.
fn split_repo(repo: &str) -> Result<(&str, &str), GitError> {
    match repo.split_once('/') {
        Some((owner, name)) if !owner.is_empty() && !name.is_empty() && !name.contains('/') => {
            Ok((owner, name))
        }
        _ => Err(GitError::other(format!(
            "{repo:?} isn't a repository's owner/name"
        ))),
    }
}

/// Whether two addresses share a scheme, host and port.
fn same_origin(a: &Url, b: &Url) -> bool {
    a.scheme() == b.scheme() && a.host_str() == b.host_str() && a.port() == b.port()
}
