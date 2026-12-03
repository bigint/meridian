//! Torii's control API: HTTP over a Unix socket, served by `torii run` and
//! called by the other commands of the CLI.

pub mod api;
pub mod client;
pub mod server;
