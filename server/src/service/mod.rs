//! What a service is: its settings, checked, and its variables, sealed. The
//! settings are stored as JSON in `services.settings` (and `draft`), and each
//! deployment keeps a copy in `deployments.settings`.

mod row;
mod variables;

use std::fmt;

use serde::{Deserialize, Serialize};

pub use self::row::{
    Service, auto_deploying, domains, get, on_server, pause_auto_deploy, set_head, set_settings,
};
pub use self::variables::{
    Names, VariablesError, env, open_deployment_variables, open_variable,
    seal_deployment_variables, seal_variable,
};

/// The default port a service listens on.
pub const DEFAULT_PORT: i64 = 8080;

/// The longest Dockerfile path kept, in bytes.
const MAX_PATH: usize = 255;

/// A service's settings, as the UI edits them and a deployment keeps them.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Settings {
    pub source: Source,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub build_command: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub start_command: String,
    pub port: i64,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub health_path: String,
    pub restart: Restart,
    #[serde(default)]
    pub auto_deploy: bool,
}

/// Where a service's image comes from: a GitHub repository's branch that
/// Meridian builds, or an image someone else built.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Source {
    /// `repo` or `image`.
    pub kind: String,
    /// `owner/name`.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub repo: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub branch: String,
    /// The directory to build in; empty is the repository's root.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub root_dir: String,
    /// The Dockerfile to build with, relative to `root_dir`, which stays the
    /// build's context; empty is `Dockerfile` there when it has one, else
    /// Railpack.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub dockerfile_path: String,
    /// A full image reference with a tag or a digest.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub image: String,
}

/// What Docker does when the service's container exits.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Restart {
    /// `no`, `on-failure` or `always`.
    pub policy: String,
    pub max_retries: i64,
}

/// A source built from a GitHub repository.
pub const KIND_REPO: &str = "repo";
/// A source that is an image someone else built.
pub const KIND_IMAGE: &str = "image";

/// Whether `name` may name a service or a project: lower case letters,
/// digits and dashes, starting with a letter, at most 31 long.
pub fn valid_name(name: &str) -> bool {
    let mut chars = name.chars();
    chars.next().is_some_and(|c| c.is_ascii_lowercase())
        && name.len() <= 31
        && chars.all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-')
}

/// Whether `name` may name a variable: letters, digits and underscores, not
/// starting with a digit.
pub fn valid_variable_name(name: &str) -> bool {
    let mut chars = name.chars();
    chars
        .next()
        .is_some_and(|c| c.is_ascii_alphabetic() || c == '_')
        && chars.all(|c| c.is_ascii_alphanumeric() || c == '_')
}

/// Whether `repo` is `owner/name`.
fn valid_repo(repo: &str) -> bool {
    let part = |p: &str| {
        !p.is_empty()
            && p.chars()
                .all(|c| c.is_ascii_alphanumeric() || matches!(c, '_' | '.' | '-'))
    };
    repo.split_once('/')
        .is_some_and(|(owner, name)| part(owner) && part(name))
}

/// What is wrong with settings: one problem per line.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Problems(pub Vec<&'static str>);

impl fmt::Display for Problems {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.0.join("\n"))
    }
}

impl std::error::Error for Problems {}

impl Settings {
    /// A new service's settings for a source of `kind`.
    pub fn defaults(kind: &str) -> Self {
        Self {
            source: Source {
                kind: kind.to_owned(),
                repo: String::new(),
                branch: String::new(),
                root_dir: String::new(),
                dockerfile_path: String::new(),
                image: String::new(),
            },
            build_command: String::new(),
            start_command: String::new(),
            port: DEFAULT_PORT,
            health_path: String::new(),
            restart: Restart {
                policy: "on-failure".to_owned(),
                max_retries: 10,
            },
            auto_deploy: kind == KIND_REPO,
        }
    }

    /// What, if anything, is wrong with these settings.
    pub fn validate(&self) -> Result<(), Problems> {
        let mut bad = Vec::new();
        let source = &self.source;
        match source.kind.as_str() {
            KIND_REPO => {
                if source.repo.is_empty() {
                    bad.push("repository is required");
                } else if !valid_repo(&source.repo) {
                    bad.push("repository must be owner/name");
                }
                if source.branch.is_empty() {
                    bad.push("branch is required");
                }
                let dir = source.root_dir.as_str();
                if !dir.is_empty() {
                    if dir.starts_with('/') || dir.ends_with('/') {
                        bad.push("root directory has no leading or trailing slash");
                    } else if leaves_root(dir) {
                        bad.push("root directory can't leave the repository");
                    }
                }
                let file = source.dockerfile_path.as_str();
                if !file.is_empty() {
                    if file.starts_with('/') || file.ends_with('/') {
                        bad.push("Dockerfile path has no leading or trailing slash");
                    } else if leaves_root(file) {
                        bad.push("Dockerfile path can't leave the root directory");
                    } else if file.len() > MAX_PATH {
                        bad.push("Dockerfile path is at most 255 characters");
                    }
                }
            }
            KIND_IMAGE => {
                if source.image.is_empty() {
                    bad.push("image is required");
                } else if !has_tag(&source.image) {
                    bad.push("image needs a tag, such as :latest, or a digest");
                }
            }
            _ => bad.push("source must be a repository or an image"),
        }
        if !(1..=65535).contains(&self.port) {
            bad.push("port must be between 1 and 65535");
        }
        if !self.health_path.is_empty() && !self.health_path.starts_with('/') {
            bad.push("health check path starts with /");
        }
        if !matches!(self.restart.policy.as_str(), "no" | "on-failure" | "always") {
            bad.push("restart policy must be no, on-failure or always");
        }
        if self.restart.max_retries < 0 {
            bad.push("max retries can't be negative");
        }
        if bad.is_empty() {
            Ok(())
        } else {
            Err(Problems(bad))
        }
    }

    /// Whether going from `self` to `next` needs a new image, not only a new
    /// container from the same image.
    pub fn needs_build(&self, next: &Self) -> bool {
        self.source != next.source
            || self.build_command != next.build_command
            || self.start_command != next.start_command
    }
}

/// Whether a relative directory, once `.` and `..` are resolved, climbs out
/// of where it starts.
fn leaves_root(dir: &str) -> bool {
    let mut depth = 0usize;
    for part in dir.split('/') {
        match part {
            "" | "." => {}
            ".." => match depth.checked_sub(1) {
                Some(d) => depth = d,
                None => return true,
            },
            _ => depth += 1,
        }
    }
    false
}

/// Whether an image reference names a tag or a digest. A colon before the
/// last slash is a registry's port, not a tag.
pub fn has_tag(reference: &str) -> bool {
    if reference.contains('@') {
        return true;
    }
    let last = reference.rsplit('/').next().unwrap_or(reference);
    last.contains(':') && !last.ends_with(':')
}
