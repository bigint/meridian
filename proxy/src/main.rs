//! The proxy, Meridian's reverse proxy, and the CLI that controls it.

mod access_log;
mod cli;
mod control;
mod first_bytes;
mod health;
mod idle;
mod limits;
mod proxy;
mod remote;
mod serve;
mod service;
mod state;
mod stdout;
mod table;
mod tls;
mod trust;
mod upstream;

use std::env;
use std::io::{self, Write as _};
use std::path::PathBuf;
use std::process::ExitCode;
use std::time::Duration;

use anyhow::Context as _;
use clap::Parser as _;
use tokio_util::sync::CancellationToken;

use crate::access_log::AccessLog;
use crate::cli::{Cli, Command, RunArgs};
use crate::serve::ServeError;
use crate::stdout::Stdout;
use meridian_proto::proxy::client::ControlClient;
use meridian_proto::runtime::{
    EXIT_CONFIG, LogFormat, VERSION, init_tracing_to, report, shutdown_signal,
};

/// How long the last log lines get to reach stdout on the way out.
const STDOUT_FLUSH_TIMEOUT: Duration = Duration::from_secs(2);

#[global_allocator]
static GLOBAL: mimalloc::MiMalloc = mimalloc::MiMalloc;

fn main() -> ExitCode {
    let cli = Cli::parse();
    let client = || ControlClient::new(socket_path());
    let done = match cli.command {
        Command::Run(args) => return serve(args),
        Command::Version => writeln!(io::stdout(), "{VERSION}").map_err(anyhow::Error::from),
        Command::Deploy(args) => block_on(cli::deploy(&client(), args)),
        Command::Remove { service } => block_on(cli::remove(&client(), &service)),
        Command::List => block_on(cli::list(&client())),
        Command::Remote(args) => block_on(cli::remote(&client(), args)),
    };
    match done {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) => {
            eprintln!("meridian-proxy: {err:#}");
            ExitCode::FAILURE
        }
    }
}

/// `meridian-proxy run`: logs on stdout beside the access log, and shuts
/// down gracefully on SIGINT or SIGTERM. A fallback certificate that won't
/// load exits 78: starting again won't fix it.
fn serve(args: RunArgs) -> ExitCode {
    let stdout = match Stdout::start() {
        Ok(stdout) => stdout,
        Err(err) => {
            eprintln!("meridian-proxy: start the stdout writer: {err}");
            return ExitCode::FAILURE;
        }
    };
    init_tracing_to(stdout.clone(), LogFormat::of(&io::stdout()), "info");

    let served = match tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
    {
        Ok(runtime) => {
            let served = runtime.block_on(async {
                let shutdown = CancellationToken::new();
                let signalled = shutdown_signal().context("listen for signals")?;
                let on_signal = shutdown.clone();
                tokio::spawn(async move {
                    signalled.await;
                    on_signal.cancel();
                });
                serve::run(args, AccessLog::new(stdout.clone()), shutdown)
                    .await
                    .map_err(anyhow::Error::from)
            });
            // Responses still open log their lines as the runtime drops them.
            drop(runtime);
            served
        }
        Err(err) => Err(anyhow::Error::new(err).context("start the async runtime")),
    };
    let code = match served {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) => {
            tracing::error!(error = %report(err.as_ref()), "stopped");
            if matches!(err.downcast_ref(), Some(ServeError::Tls(_))) {
                ExitCode::from(EXIT_CONFIG)
            } else {
                ExitCode::FAILURE
            }
        }
    };
    stdout.flush(STDOUT_FLUSH_TIMEOUT);
    code
}

/// Runs a client command on a single-threaded runtime.
fn block_on<E>(command: impl Future<Output = Result<(), E>>) -> anyhow::Result<()>
where
    E: Into<anyhow::Error>,
{
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .context("start the async runtime")?;
    runtime.block_on(command).map_err(Into::into)
}

/// The control socket the client commands use: `MERIDIAN_PROXY_SOCKET`, else the
/// default.
fn socket_path() -> PathBuf {
    env::var_os("MERIDIAN_PROXY_SOCKET")
        .filter(|socket| !socket.is_empty())
        .map_or_else(|| PathBuf::from(cli::DEFAULT_SOCKET), PathBuf::from)
}
