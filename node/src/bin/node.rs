//! The `meridian-node` command on every server: keeps the server's
//! containers as Meridian wants them, runs its part of the mesh, and
//! observes the server for Meridian.

use std::process::ExitCode;

#[global_allocator]
static GLOBAL: mimalloc::MiMalloc = mimalloc::MiMalloc;

fn main() -> ExitCode {
    meridian_node::node_main()
}
