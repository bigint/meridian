mod agent;
mod backoff;
mod build;
mod cli;
mod docker;
mod link;
mod meridian;
mod network;
mod node;
mod ws;

pub use cli::builder::main as builder_main;
pub use cli::node::main as node_main;

use meridian_proto::runtime::version;

fn env_or(name: &str, default: &str) -> String {
    env_set(name).unwrap_or_else(|| default.to_owned())
}

fn env_set(name: &str) -> Option<String> {
    std::env::var(name).ok().filter(|value| !value.is_empty())
}
