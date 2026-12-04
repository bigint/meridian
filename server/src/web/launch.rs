//! How Next.js is started: its argv and its whole environment.
//!
//! The environment carries nothing from Meridian's, so Node never sees
//! `MERIDIAN_SECRET_KEY` or any other secret. It has no address for the API
//! either: the Next.js server never calls it.

use std::ffi::OsString;
use std::os::unix::fs::PermissionsExt as _;
use std::path::{Path, PathBuf};

use crate::config::Config;

/// The `PATH` Node runs with.
const CHILD_PATH: &str = "/usr/local/bin:/usr/bin:/bin";

/// One way to run the Next.js build in a directory.
#[derive(Clone, Debug)]
pub struct Launch {
    pub program: PathBuf,
    pub args: Vec<OsString>,
    pub env: Vec<(String, String)>,
    pub dir: PathBuf,
}

impl Launch {
    /// How to run the build in `MERIDIAN_WEB_DIR`, or `None` when it is
    /// unset: in development something else runs Next.js at
    /// `MERIDIAN_WEB_ADDR`.
    pub async fn for_config(config: &Config) -> Option<Self> {
        if config.web_dir.is_empty() {
            return None;
        }
        let (host, port) = split_addr(&config.web_addr);
        let env = vec![
            ("NODE_ENV".to_owned(), "production".to_owned()),
            ("PORT".to_owned(), port.to_owned()),
            ("HOSTNAME".to_owned(), host.to_owned()),
            ("MERIDIAN_VERSION".to_owned(), config.version.clone()),
            ("PATH".to_owned(), CHILD_PATH.to_owned()),
        ];
        let dir = PathBuf::from(&config.web_dir);
        // An absolute path when the directory is, so the one process can be
        // found by its command line.
        let script = dir.join("start.mjs").into_os_string();

        if config.web_user.is_empty() {
            // Node's PATH may not cover where node is installed here, so it
            // is found on ours.
            let program = find_on_path("node")
                .await
                .unwrap_or_else(|| PathBuf::from("node"));
            return Some(Self {
                program,
                args: vec![script],
                env,
                dir,
            });
        }
        // sudo's own environment is cleaned by sudo; env's is ours to set.
        let mut args: Vec<OsString> = vec![
            "--non-interactive".into(),
            format!("--user={}", config.web_user).into(),
            "/usr/bin/env".into(),
            "--ignore-environment".into(),
        ];
        args.extend(env.iter().map(|(k, v)| OsString::from(format!("{k}={v}"))));
        args.push("node".into());
        args.push(script);
        Some(Self {
            program: PathBuf::from("/usr/bin/sudo"),
            args,
            env,
            dir,
        })
    }
}

/// `host:port` as its host and port; an IPv6 host without brackets.
pub fn split_addr(addr: &str) -> (&str, &str) {
    match addr.rsplit_once(':') {
        Some((host, port)) => (host.trim_start_matches('[').trim_end_matches(']'), port),
        None => (addr, ""),
    }
}

/// The first executable file named `name` in this process's `PATH`.
async fn find_on_path(name: &str) -> Option<PathBuf> {
    let path = std::env::var_os("PATH")?;
    for dir in std::env::split_paths(&path) {
        let candidate = dir.join(name);
        if is_executable(&candidate).await {
            return Some(candidate);
        }
    }
    None
}

async fn is_executable(path: &Path) -> bool {
    tokio::fs::metadata(path)
        .await
        .is_ok_and(|m| m.is_file() && m.permissions().mode() & 0o111 != 0)
}
