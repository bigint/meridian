//! Runs on Meridian's servers: `meridian-node` keeps a server's containers
//! as Meridian wants them and observes the server for it, and
//! `meridian-builder` builds Meridian's deployments on a builder.
//! The binaries are in `src/bin`; this library is everything they run, so
//! each command's module stands on its own.

pub mod agent;
pub mod build;
pub mod cli;
pub mod docker;
pub mod meridian;
pub mod mesh;
pub mod node;
pub mod report;

/// `MERIDIAN_VERSION` at build time, else `dev`: sent in the User-Agent,
/// and the tag of the proxy image a node runs.
pub const VERSION: &str = match option_env!("MERIDIAN_VERSION") {
    Some(version) => version,
    None => "dev",
};

/// An environment variable, else `default` when unset, empty or not UTF-8.
pub(crate) fn env_or(name: &str, default: &str) -> String {
    std::env::var(name)
        .ok()
        .filter(|value| !value.is_empty())
        .unwrap_or_else(|| default.to_owned())
}
