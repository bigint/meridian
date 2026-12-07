//! The proxy, Meridian's reverse proxy.

mod access_log;
mod cli;
mod control;
mod health;
mod limits;
mod proxy;
mod remote;
mod serve;
mod service;
mod state;
mod stdout;
mod table;
mod trace;
mod trust;
mod upstream;

use std::io::{self, Write as _};
use std::process::ExitCode;
use std::time::Duration;

use anyhow::Context as _;
use clap::Parser as _;
use tokio_util::sync::CancellationToken;

use crate::access_log::AccessLog;
use crate::cli::{Cli, Command};
use crate::stdout::Stdout;
use meridian_proto::runtime::{LogFormat, init_tracing_to, report, shutdown_signal, version};

/// How long the last log lines get to reach stdout on the way out.
const STDOUT_FLUSH_TIMEOUT: Duration = Duration::from_secs(2);

#[global_allocator]
static GLOBAL: mimalloc::MiMalloc = mimalloc::MiMalloc;

fn main() -> ExitCode {
    let done = match Cli::parse().command {
        Command::Run => return serve(),
        Command::Hold => block_on(hold()),
        Command::Version => writeln!(io::stdout(), "{}", version()).map_err(anyhow::Error::from),
        Command::List => block_on(cli::list()),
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
/// down gracefully on SIGINT or SIGTERM.
fn serve() -> ExitCode {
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
                serve::run(AccessLog::new(stdout.clone()), shutdown)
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
            ExitCode::FAILURE
        }
    };
    stdout.flush(STDOUT_FLUSH_TIMEOUT);
    code
}

/// `meridian-proxy hold`: waits for SIGINT or SIGTERM.
async fn hold() -> anyhow::Result<()> {
    shutdown_signal().context("listen for signals")?.await;
    Ok(())
}

/// Runs a client command on a single-threaded runtime.
fn block_on(command: impl Future<Output = anyhow::Result<()>>) -> anyhow::Result<()> {
    let runtime = tokio::runtime::Builder::new_current_thread()
        .enable_all()
        .build()
        .context("start the async runtime")?;
    runtime.block_on(command)
}
