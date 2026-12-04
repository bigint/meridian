//! The proxy, Meridian's reverse proxy, and the CLI that controls it.

mod access_log;
mod cli;
mod control;
mod duration;
mod first_bytes;
mod health;
mod proxy;
mod remote;
mod report;
mod serve;
mod service;
mod state;
mod table;
mod tls;

use std::env;
use std::io::{self, Write as _};
use std::path::PathBuf;
use std::process::ExitCode;

use anyhow::Context as _;
use clap::Parser as _;
use tokio::signal::unix::{SignalKind, signal};
use tokio_util::sync::CancellationToken;
use tracing_subscriber::EnvFilter;

use crate::cli::{Cli, Command, RunArgs};
use meridian_proto::proxy::client::ControlClient;

#[global_allocator]
static GLOBAL: mimalloc::MiMalloc = mimalloc::MiMalloc;

fn main() -> ExitCode {
    match run(Cli::parse()) {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) => {
            eprintln!("meridian-proxy: {err:#}");
            ExitCode::FAILURE
        }
    }
}

fn run(cli: Cli) -> anyhow::Result<()> {
    let client = || ControlClient::new(socket_path());
    match cli.command {
        Command::Version => writeln!(io::stdout(), "{}", cli::VERSION)?,
        Command::Run(args) => serve(args)?,
        Command::Deploy(args) => block_on(cli::deploy(&client(), args))??,
        Command::Remove { service } => block_on(cli::remove(&client(), &service))??,
        Command::List => block_on(cli::list(&client()))??,
        Command::Remote(args) => block_on(cli::remote(&client(), args))??,
    }
    Ok(())
}

/// `meridian-proxy run`: logs as JSON on stdout, beside the access log, and shuts
/// down gracefully on SIGINT or SIGTERM.
fn serve(args: RunArgs) -> anyhow::Result<()> {
    tracing_subscriber::fmt()
        .json()
        .flatten_event(true)
        // Events carry their own `target` field: the backend.
        .with_target(false)
        .with_current_span(false)
        .with_span_list(false)
        .with_env_filter(
            EnvFilter::try_from_default_env().unwrap_or_else(|_| EnvFilter::new("info")),
        )
        .with_writer(io::stdout)
        .init();

    let runtime = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
        .context("start the async runtime")?;
    runtime.block_on(async {
        let shutdown = CancellationToken::new();
        let mut interrupt = signal(SignalKind::interrupt()).context("listen for SIGINT")?;
        let mut terminate = signal(SignalKind::terminate()).context("listen for SIGTERM")?;
        let on_signal = shutdown.clone();
        tokio::spawn(async move {
            tokio::select! {
                _ = interrupt.recv() => {}
                _ = terminate.recv() => {}
            }
            tracing::info!("shutting down");
            on_signal.cancel();
        });
        serve::run(args, shutdown)
            .await
            .map_err(anyhow::Error::from)
    })
}

/// Runs a client command on a single-threaded runtime.
fn block_on<F: Future>(future: F) -> anyhow::Result<F::Output> {
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .context("start the async runtime")?;
    Ok(runtime.block_on(future))
}

/// The control socket the client commands use: `MERIDIAN_PROXY_SOCKET`, else the
/// default.
fn socket_path() -> PathBuf {
    env::var_os("MERIDIAN_PROXY_SOCKET")
        .filter(|socket| !socket.is_empty())
        .map_or_else(|| PathBuf::from(cli::DEFAULT_SOCKET), PathBuf::from)
}
