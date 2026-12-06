//! The `meridian-builder` command on a builder: builds Meridian's
//! deployments with BuildKit.

use std::process::ExitCode;

#[global_allocator]
static GLOBAL: mimalloc::MiMalloc = mimalloc::MiMalloc;

fn main() -> ExitCode {
    meridian_node::builder_main()
}
