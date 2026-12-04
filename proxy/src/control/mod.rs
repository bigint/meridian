//! The proxy's control API: HTTP over a Unix socket, served by `meridian-proxy run` and
//! called by the other commands of the CLI.

pub mod api;
pub mod client;
pub mod server;
