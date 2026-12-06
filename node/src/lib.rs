//! Runs on Meridian's servers: `meridian-node` keeps a server's containers
//! as Meridian wants them and observes the server for it, and
//! `meridian-builder` builds Meridian's deployments on a builder.
//! The binaries in `src/bin` only call [`node_main`] and [`builder_main`];
//! this library is everything they run, so each command's module stands on
//! its own.

mod agent;
mod backoff;
mod build;
mod cli;
mod docker;
mod meridian;
mod network;
mod node;

pub use cli::builder::main as builder_main;
pub use cli::node::main as node_main;

/// Sent in the User-Agent, and the tag of the proxy image a node runs.
use meridian_proto::runtime::version;

/// An environment variable, else `default` when unset, empty or not UTF-8.
fn env_or(name: &str, default: &str) -> String {
    env_set(name).unwrap_or_else(|| default.to_owned())
}

/// An environment variable, when it is set and not empty.
fn env_set(name: &str) -> Option<String> {
    std::env::var(name).ok().filter(|value| !value.is_empty())
}
