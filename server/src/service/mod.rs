mod credentials;
mod row;
mod variables;
mod watch;

use meridian_proto::node;
use serde::{Deserialize, Serialize};
use ts_rs::TS;
use uuid::Uuid;

use crate::form::FieldErrors;

pub use self::credentials::{
    CredentialsError, Sealed, clear_credentials, credentials, registry_account, sealed_credentials,
    set_credentials,
};
pub use self::row::{
    DROP_VOLUMES_FOR, Named, Service, auto_deploying, domains, domains_of, get, pause_auto_deploy,
    remember_deleted, remember_dropped, set_head, set_settings, with_ids,
};
pub use self::variables::{
    Names, VariablesError, env, open_deployment_variables, open_variable,
    seal_deployment_variables, seal_variable,
};
pub use self::watch::watches;

pub const DEFAULT_PORT: i64 = 8080;

const MAX_PATH: usize = 255;
const MAX_WATCH_PATHS: usize = 100;

/// Kept short: a node applies units one at a time, so a container that never answers holds up the node.
const DEFAULT_HEALTH_TIMEOUT: i64 = 60;
const MAX_HEALTH_TIMEOUT: i64 = node::MAX_HEALTH_TIMEOUT.as_secs().cast_signed();
/// In MiB: a quarter of a GiB to 8 GiB.
const MEMORY_MIB: std::ops::RangeInclusive<i64> = 256..=8192;
const DEFAULT_MEMORY_MIB: i64 = 1024;
/// In thousandths of a core: a quarter of a core to 8 cores.
const CPU_MILLICORES: std::ops::RangeInclusive<i64> = 250..=8000;
const DEFAULT_CPU_MILLICORES: i64 = 1000;

/// A service's settings, as the UI edits them and a deployment keeps them.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize, TS)]
#[ts(rename = "ServiceSettings")]
pub struct Settings {
    pub source: Source,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub build_command: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub start_command: Option<String>,
    pub port: i64,
    /// Path a new container must answer 2xx or 3xx at before it takes traffic; none waits for its port.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub health_path: Option<String>,
    /// Seconds a new container has to pass its health check: 1 to 600.
    pub health_timeout: i64,
    pub restart: Restart,
    pub auto_deploy: bool,
    /// With a volume it runs on one node.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub volume: Option<Volume>,
    /// Memory limit per container, in MiB: 256 to 8192.
    pub memory_mib: i64,
    /// CPU limit per container, in thousandths of a core: 250 to 8000.
    pub cpu_millicores: i64,
    /// Gitignore-style patterns a push must change to deploy, `!` to exclude; empty is the whole root directory.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    #[ts(optional = nullable)]
    pub watch_paths: Vec<String>,
}

/// A service's volume.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize, TS)]
#[ts(rename = "ServiceVolume")]
pub struct Volume {
    /// Absolute mount path.
    pub path: String,
    /// New on every attach; the Docker volume is named after it.
    pub id: Uuid,
}

/// A GitHub branch Meridian builds, or an image built elsewhere; parts that don't apply are left out.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize, TS)]
#[ts(rename = "ServiceSource")]
pub struct Source {
    pub kind: SourceKind,
    /// `owner/name`.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub repo: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub branch: Option<String>,
    /// The directory to build in; none is the repository root.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub root_dir: Option<String>,
    /// Relative to `root_dir`; none uses its `Dockerfile` if there is one, else Railpack.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub dockerfile_path: Option<String>,
    /// A full image reference with a tag or a digest.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub image: Option<String>,
}

impl Source {
    pub fn same_branch(&self, other: &Self) -> bool {
        self.repo == other.repo && self.branch == other.branch
    }

    pub fn image(&self) -> Option<&str> {
        self.image
            .as_deref()
            .filter(|_| self.kind == SourceKind::Image)
    }

    pub fn branch(&self) -> Option<(&str, &str)> {
        if self.kind != SourceKind::Repo {
            return None;
        }
        Some((self.repo.as_deref()?, self.branch.as_deref()?))
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize, TS)]
#[serde(rename_all = "lowercase")]
pub enum SourceKind {
    /// A GitHub branch, which Meridian builds.
    Repo,
    /// An image built elsewhere.
    Image,
}

/// What Docker does when the service's container exits.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize, TS)]
#[ts(rename = "ServiceRestart")]
pub struct Restart {
    #[ts(as = "crate::api::model::RestartPolicy")]
    pub policy: node::RestartPolicy,
    pub max_retries: i64,
}

pub fn valid_name(name: &str) -> bool {
    let mut chars = name.chars();
    chars.next().is_some_and(|c| c.is_ascii_lowercase())
        && name.len() <= 31
        && chars.all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-')
}

pub fn valid_variable_name(name: &str) -> bool {
    let mut chars = name.chars();
    chars
        .next()
        .is_some_and(|c| c.is_ascii_alphabetic() || c == '_')
        && chars.all(|c| c.is_ascii_alphanumeric() || c == '_')
}

fn valid_repo(repo: &str) -> bool {
    let part = |p: &str| {
        !p.is_empty()
            && p.chars()
                .all(|c| c.is_ascii_alphanumeric() || matches!(c, '_' | '.' | '-'))
    };
    repo.split_once('/')
        .is_some_and(|(owner, name)| part(owner) && part(name))
}

impl Settings {
    pub fn defaults(kind: SourceKind) -> Self {
        Self {
            source: Source {
                kind,
                repo: None,
                branch: None,
                root_dir: None,
                dockerfile_path: None,
                image: None,
            },
            build_command: None,
            start_command: None,
            port: DEFAULT_PORT,
            health_path: None,
            health_timeout: DEFAULT_HEALTH_TIMEOUT,
            restart: Restart {
                policy: node::RestartPolicy::OnFailure,
                max_retries: 10,
            },
            auto_deploy: kind == SourceKind::Repo,
            volume: None,
            memory_mib: DEFAULT_MEMORY_MIB,
            cpu_millicores: DEFAULT_CPU_MILLICORES,
            watch_paths: Vec::new(),
        }
    }

    /// A deployment from before every service had limits has none, or ones outside the range.
    #[must_use]
    pub fn limited(mut self) -> Self {
        let limit = |n: i64, default: i64, range: std::ops::RangeInclusive<i64>| match n {
            0 => default,
            n => n.clamp(*range.start(), *range.end()),
        };
        self.memory_mib = limit(self.memory_mib, DEFAULT_MEMORY_MIB, MEMORY_MIB);
        self.cpu_millicores = limit(self.cpu_millicores, DEFAULT_CPU_MILLICORES, CPU_MILLICORES);
        self
    }

    pub fn validate(&self) -> Result<(), FieldErrors> {
        let mut bad = FieldErrors::new();
        let source = &self.source;
        if source.kind == SourceKind::Image {
            match source.image.as_deref() {
                None => bad.add("image", "is required"),
                Some(image) if !has_tag(image) => {
                    bad.add("image", "needs a tag, such as :latest, or a digest");
                }
                Some(_) => {}
            }
        } else {
            match source.repo.as_deref() {
                None => bad.add("repo", "is required"),
                Some(repo) if !valid_repo(repo) => bad.add("repo", "must be owner/name"),
                Some(_) => {}
            }
            match source.branch.as_deref() {
                None => bad.add("branch", "is required"),
                Some(branch) if branch.len() > MAX_PATH => {
                    bad.add("branch", "is at most 255 characters");
                }
                Some(_) => {}
            }
            if let Some(dir) = source.root_dir.as_deref() {
                if dir.starts_with('/') || dir.ends_with('/') {
                    bad.add("root_dir", "has no leading or trailing slash");
                } else if leaves_root(dir) {
                    bad.add("root_dir", "can't leave the repository");
                }
            }
            if let Some(file) = source.dockerfile_path.as_deref() {
                if file.starts_with('/') || file.ends_with('/') {
                    bad.add("dockerfile_path", "has no leading or trailing slash");
                } else if leaves_root(file) {
                    bad.add("dockerfile_path", "can't leave the root directory");
                } else if file.len() > MAX_PATH {
                    bad.add("dockerfile_path", "is at most 255 characters");
                }
            }
        }
        if !(1..=65535).contains(&self.port) {
            bad.add("port", "must be between 1 and 65535");
        }
        if self
            .health_path
            .as_deref()
            .is_some_and(|path| !path.starts_with('/'))
        {
            bad.add("health_path", "starts with /");
        }
        if !(1..=MAX_HEALTH_TIMEOUT).contains(&self.health_timeout) {
            bad.add("health_timeout", "must be between 1 and 600 seconds");
        }
        if self.restart.max_retries < 0 {
            bad.add("max_retries", "can't be negative");
        }
        if let Some(Err(message)) = self.volume.as_ref().map(|v| check_volume_path(&v.path)) {
            bad.add("volume", message);
        }
        if !MEMORY_MIB.contains(&self.memory_mib) {
            bad.add("memory_mib", "must be between 256 and 8192 MiB");
        }
        if !CPU_MILLICORES.contains(&self.cpu_millicores) {
            bad.add("cpu_millicores", "must be between 0.25 and 8 cores");
        }
        if let Err(message) = check_watch_paths(&self.watch_paths) {
            bad.add("watch_paths", message);
        }
        bad.into_result()
    }

    pub fn needs_build(&self, next: &Self) -> bool {
        self.source != next.source
            || self.build_command != next.build_command
            || self.start_command != next.start_command
    }

    pub fn has_volume(&self) -> bool {
        self.volume.is_some()
    }
}

/// A colon or a comma would break the container's mount option.
pub fn check_volume_path(path: &str) -> Result<(), &'static str> {
    if !path.starts_with('/') {
        return Err("starts with /");
    }
    if path.len() > MAX_PATH {
        return Err("is at most 255 characters");
    }
    if !path
        .chars()
        .all(|c| c.is_ascii_alphanumeric() || matches!(c, '/' | '.' | '_' | '-'))
    {
        return Err("uses only letters, digits and / . _ -");
    }
    if path.split('/').any(|part| part == "..") {
        return Err("can't contain ..");
    }
    if path.split('/').all(|part| part.is_empty() || part == ".") {
        return Err("can't be /");
    }
    Ok(())
}

fn check_watch_paths(paths: &[String]) -> Result<(), &'static str> {
    if paths.len() > MAX_WATCH_PATHS {
        return Err("are at most 100");
    }
    for path in paths {
        if path.trim().is_empty() || path.trim() == "!" {
            return Err("can't be blank");
        }
        if path.trim() != path {
            return Err("have no leading or trailing spaces");
        }
        if path.len() > MAX_PATH {
            return Err("are at most 255 characters each");
        }
        if let Some(why) = watch::unsupported(path) {
            return Err(why);
        }
    }
    Ok(())
}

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

/// A colon before the last slash is a registry's port, not a tag.
pub fn has_tag(reference: &str) -> bool {
    if reference.contains('@') {
        return true;
    }
    let last = reference.rsplit('/').next().unwrap_or(reference);
    last.contains(':') && !last.ends_with(':')
}
