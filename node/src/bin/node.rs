//! The `meridian-node` command on every server: keeps the server's
//! containers as Meridian wants them, keeps its firewall, and observes the
//! server for Meridian.

use std::process::ExitCode;

#[global_allocator]
static GLOBAL: mimalloc::MiMalloc = mimalloc::MiMalloc;

fn main() -> ExitCode {
    meridian_node::node_main()
}
