mod agent;
mod backoff;
mod cli;
mod docker;
mod link;
mod meridian;
mod network;
mod node;
mod ws;

use std::process::ExitCode;

use meridian_proto::runtime::{env_set, version};

#[global_allocator]
static GLOBAL: mimalloc::MiMalloc = mimalloc::MiMalloc;

fn main() -> ExitCode {
    cli::main()
}
