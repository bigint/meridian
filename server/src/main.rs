use std::io::{self, Write as _};
use std::process::ExitCode;

use anyhow::Context as _;
use clap::{CommandFactory as _, FromArgMatches as _, Parser, Subcommand};

use crate::commands::{healthcheck, join_token, reset_password, setup_code, types};
use crate::serve::serve_command;

mod agents;
mod api;
mod auth;
mod buildjobs;
mod clickhouse;
mod cloudflare;
mod commands;
mod config;
mod deployments;
mod desired;
mod explore;
mod fleet;
mod form;
mod githost;
mod github;
mod history;
mod ingest;
mod join;
mod leader;
mod listen;
mod live;
mod liveness;
mod middleware;
mod placement;
mod regions;
mod registry;
mod scheduler;
mod serve;
mod servers;
mod service;
mod store;
mod tasks;
mod telemetry;
mod vault;
mod web;
mod world;

#[global_allocator]
static GLOBAL: mimalloc::MiMalloc = mimalloc::MiMalloc;

#[derive(Parser)]
#[command(
    name = "meridian",
    about = "Meridian, a self-hosted platform for your apps"
)]
struct Cli {
    #[command(subcommand)]
    command: Option<Command>,
}

#[derive(Subcommand)]
enum Command {
    /// Serve Meridian (the default).
    Serve,
    /// Print the code that opens first run.
    SetupCode,
    /// Make a one-time join token for a server with these roles and print it.
    JoinToken {
        /// The server's roles, comma-separated: control, builder, node.
        #[arg(long, value_name = "R[,R...]")]
        roles: String,
    },
    /// Set the user's password from stdin and sign out every session.
    ResetPassword,
    /// Print the API's types as TypeScript.
    Types,
    /// Exit 0 when this server's `/up` answers 200, else 1.
    Healthcheck,
}

fn main() -> ExitCode {
    // The version is known only at run time.
    let version: &'static str = Box::leak(config::version_from_env().into_boxed_str());
    let matches = Cli::command().version(version).get_matches();
    let cli = match Cli::from_arg_matches(&matches) {
        Ok(cli) => cli,
        Err(err) => err.exit(),
    };
    match cli.command.unwrap_or(Command::Serve) {
        Command::Serve => serve_command(),
        Command::SetupCode => setup_code(),
        Command::JoinToken { roles } => join_token(&roles),
        Command::ResetPassword => reset_password(),
        Command::Types => types(),
        Command::Healthcheck => healthcheck(),
    }
}

fn block_on<F: Future>(future: F) -> anyhow::Result<F::Output> {
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
        .context("start the async runtime")?;
    Ok(runtime.block_on(future))
}

fn print_line(value: &str) -> ExitCode {
    match writeln!(io::stdout(), "{value}") {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) => {
            eprintln!("meridian: {err}");
            ExitCode::FAILURE
        }
    }
}
