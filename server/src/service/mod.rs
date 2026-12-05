//! What a service is: its settings, checked, and its variables, sealed. The
//! settings are stored as JSON in `services.settings` (and `draft`), and each
//! deployment keeps a copy in `deployments.settings`.

mod credentials;
mod row;
mod variables;
mod watch;

use meridian_proto::node;
use serde::{Deserialize, Serialize};

use crate::form::FieldErrors;

pub use self::credentials::{
    CredentialsError, clear_credentials, credentials, registry_account, set_credentials,
};
pub use self::row::{
    Service, auto_deploying, deleted_with_volume, domains, get, pause_auto_deploy,
    remember_deleted, set_head, set_settings, with_ids,
};
pub use self::variables::{
    Names, VariablesError, env, open_deployment_variables, open_variable,
    seal_deployment_variables, seal_variable,
};
pub use self::watch::watches;

/// The default port a service listens on.
pub const DEFAULT_PORT: i64 = 8080;

/// The longest Dockerfile path, branch name or watch path kept, in bytes.
const MAX_PATH: usize = 255;
/// The most watch paths a service keeps.
const MAX_WATCH_PATHS: usize = 100;

/// How long a new container has to pass its health check, in seconds, unless
/// the service says otherwise: enough for most apps to start. One that runs
/// long migrations, or warms up a JVM, before it listens sets more. Kept
/// short because a node applies its units one at a time: a new container
/// that runs but never answers, such as one listening on the wrong port,
/// holds up every other service's deploys on the node for this long. One
/// that exits or restarts fails at once.
const DEFAULT_HEALTH_TIMEOUT: i64 = 60;
/// The longest health check timeout a service may set, in seconds.
const MAX_HEALTH_TIMEOUT: i64 = node::MAX_HEALTH_TIMEOUT.as_secs().cast_signed();
/// The memory limits a service may set, in MiB: from Docker's least to 1 TiB.
const MEMORY_MIB: std::ops::RangeInclusive<i64> = 6..=1 << 20;
/// The CPU limits a service may set, in thousandths of a core: from
/// Docker's least, a hundredth, to 1000 cores.
const CPU_MILLICORES: std::ops::RangeInclusive<i64> = 10..=1_000_000;

/// A service's settings, as the UI edits them and a deployment keeps them.
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Settings {
    pub source: Source,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub build_command: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub start_command: String,
    pub port: i64,
    /// The path a new container must answer 2xx or 3xx at, asked for the
    /// service's public domain, before it takes traffic; empty waits only
    /// for its port to take connections.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub health_path: String,
    /// How long a new container has to pass its health check, in seconds.
    #[serde(default = "default_health_timeout")]
    pub health_timeout: i64,
    pub restart: Restart,
    #[serde(default)]
    pub auto_deploy: bool,
    /// Where the service's volume is mounted in its container: an absolute
    /// path. Empty for none: the service then runs where `one_node` says;
    /// with one it runs on one node.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub volume_path: String,
    /// Whether it runs on one node its project may use, not on every one:
    /// for a worker, a bot or a scheduler that must not run twice. A service
    /// with a volume runs on one node either way.
    #[serde(default)]
    pub one_node: bool,
    /// The most memory each of its containers may use, in MiB; 0 for no
    /// limit.
    #[serde(default)]
    pub memory_mib: i64,
    /// The most CPU each of its containers may use, in thousandths of a
    /// core; 0 for no limit.
    #[serde(default)]
    pub cpu_millicores: i64,
    /// For a repository service: gitignore-style patterns of the files a
    /// push must change to deploy (see `watch`). Empty is every file under
    /// `root_dir`.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub watch_paths: Vec<String>,
}

/// The health check timeout of settings stored before there was one.
const fn default_health_timeout() -> i64 {
    DEFAULT_HEALTH_TIMEOUT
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

impl Source {
    /// Whether `other` names the same repository and branch, so a head read
    /// from one is the other's.
    pub fn same_branch(&self, other: &Self) -> bool {
        self.repo == other.repo && self.branch == other.branch
    }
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
            health_timeout: DEFAULT_HEALTH_TIMEOUT,
            restart: Restart {
                policy: "on-failure".to_owned(),
                max_retries: 10,
            },
            auto_deploy: kind == KIND_REPO,
            volume_path: String::new(),
            one_node: false,
            memory_mib: 0,
            cpu_millicores: 0,
            watch_paths: Vec::new(),
        }
    }

    /// What, if anything, is wrong with these settings, keyed by the name
    /// of the setting's field in the API (`repo`, `branch`, `root_dir`,
    /// `dockerfile_path`, `image`, `port`, `health_path`, `health_timeout`,
    /// `max_retries`, `volume_path`, `memory_mib`, `cpu_millicores`,
    /// `watch_paths`).
    /// The source's kind and the restart policy are the API's words,
    /// checked as it reads them.
    pub fn validate(&self) -> Result<(), FieldErrors> {
        let mut bad = FieldErrors::new();
        let source = &self.source;
        if source.kind == KIND_IMAGE {
            if source.image.is_empty() {
                bad.add("image", "is required");
            } else if !has_tag(&source.image) {
                bad.add("image", "needs a tag, such as :latest, or a digest");
            }
        } else {
            if source.repo.is_empty() {
                bad.add("repo", "is required");
            } else if !valid_repo(&source.repo) {
                bad.add("repo", "must be owner/name");
            }
            if source.branch.is_empty() {
                bad.add("branch", "is required");
            } else if source.branch.len() > MAX_PATH {
                bad.add("branch", "is at most 255 characters");
            }
            let dir = source.root_dir.as_str();
            if !dir.is_empty() {
                if dir.starts_with('/') || dir.ends_with('/') {
                    bad.add("root_dir", "has no leading or trailing slash");
                } else if leaves_root(dir) {
                    bad.add("root_dir", "can't leave the repository");
                }
            }
            let file = source.dockerfile_path.as_str();
            if !file.is_empty() {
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
        if !self.health_path.is_empty() && !self.health_path.starts_with('/') {
            bad.add("health_path", "starts with /");
        }
        if !(1..=MAX_HEALTH_TIMEOUT).contains(&self.health_timeout) {
            bad.add("health_timeout", "must be between 1 and 600 seconds");
        }
        if self.restart.max_retries < 0 {
            bad.add("max_retries", "can't be negative");
        }
        if let Err(message) = check_volume_path(&self.volume_path) {
            bad.add("volume_path", message);
        }
        if self.memory_mib != 0 && !MEMORY_MIB.contains(&self.memory_mib) {
            bad.add("memory_mib", "must be between 6 and 1048576 MiB, or 0");
        }
        if self.cpu_millicores != 0 && !CPU_MILLICORES.contains(&self.cpu_millicores) {
            bad.add(
                "cpu_millicores",
                "must be between 0.01 and 1000 cores, or 0",
            );
        }
        if let Err(message) = check_watch_paths(&self.watch_paths) {
            bad.add("watch_paths", message);
        }
        bad.into_result()
    }

    /// Whether going from `self` to `next` needs a new image, not only a new
    /// container from the same image.
    pub fn needs_build(&self, next: &Self) -> bool {
        self.source != next.source
            || self.build_command != next.build_command
            || self.start_command != next.start_command
    }

    /// Whether the service has a volume, so it runs on one node.
    pub fn has_volume(&self) -> bool {
        !self.volume_path.is_empty()
    }

    /// Whether the service runs on one node, the one it is pinned to (see
    /// `placement`), not on every node its project may use: it asks to, or
    /// it has a volume.
    pub fn on_one_node(&self) -> bool {
        self.one_node || self.has_volume()
    }
}

/// What is wrong with a volume's mount path, if anything: empty is none;
/// otherwise an absolute path other than `/`, without `..`, of letters,
/// digits and `/._-` (a colon or a comma would break the container's mount
/// option), at most 255 bytes.
fn check_volume_path(path: &str) -> Result<(), &'static str> {
    if path.is_empty() {
        return Ok(());
    }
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

/// What is wrong with a service's watch paths, if anything: at most
/// [`MAX_WATCH_PATHS`], none blank, trimmed, longer than [`MAX_PATH`], or
/// using gitignore syntax they don't have (see `watch`).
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
