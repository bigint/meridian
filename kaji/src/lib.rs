//! Kaji runs on Meridian's servers: `kaji node` keeps a server's containers
//! as Meridian wants them, and `kaji build` builds Meridian's deployments on
//! a builder. The binary is `src/main.rs`; this library is everything it
//! runs, so each command's module stands on its own.

pub mod build;
pub mod meridian;
pub mod mesh;
pub mod node;
pub mod report;

/// `MERIDIAN_VERSION` at build time, else `dev`: sent in the User-Agent,
/// and the tag of the Torii image a node runs.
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
