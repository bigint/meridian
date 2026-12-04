//! What `meridian-node` and `meridian-builder` share as commands: usage
//! errors exit 2, failures exit 1, both after `<binary>: <error>` on stderr.

use std::io::{self, IsTerminal as _, Write as _};
use std::process::ExitCode;
use std::time::Duration;

use meridian_proto::duration::format_duration;
use tokio::signal::unix::{SignalKind, signal};
use tokio_util::sync::CancellationToken;
use tracing_subscriber::EnvFilter;

const EXIT_USAGE: u8 = 2;

/// How a command failed: a usage error exits 2, anything else 1.
pub enum Exit {
    Usage(anyhow::Error),
    Failure(anyhow::Error),
}

pub fn usage(err: impl Into<anyhow::Error>) -> Exit {
    Exit::Usage(err.into())
}

pub fn failure(err: impl Into<anyhow::Error>) -> Exit {
    Exit::Failure(err.into())
}

/// The process's exit code for `result`, after `<binary>: <error>` on
/// stderr when it failed.
pub fn exit_code(binary: &str, result: Result<(), Exit>) -> ExitCode {
    match result {
        Ok(()) => ExitCode::SUCCESS,
        Err(Exit::Usage(err)) => {
            eprintln!("{binary}: {err:#}");
            ExitCode::from(EXIT_USAGE)
        }
        Err(Exit::Failure(err)) => {
            eprintln!("{binary}: {err:#}");
            ExitCode::FAILURE
        }
    }
}

/// `line` and a newline on stdout.
pub fn print(line: &str) -> Result<(), Exit> {
    writeln!(io::stdout(), "{line}").map_err(failure)
}

/// The interval, when it is positive.
pub fn checked_interval(interval: Duration) -> Result<Duration, Exit> {
    if interval.is_zero() {
        return Err(usage(anyhow::anyhow!(
            "--interval must be positive (got {})",
            format_duration(interval)
        )));
    }
    Ok(interval)
}

/// Logs go to stderr, as Docker collects them, in color only on a
/// terminal; `RUST_LOG` filters them.
pub fn init_tracing() {
    tracing_subscriber::fmt()
        .with_writer(io::stderr)
        .with_ansi(io::stderr().is_terminal())
        .with_target(false)
        .with_env_filter(
            EnvFilter::try_from_default_env().unwrap_or_else(|_| EnvFilter::new("info")),
        )
        .init();
}

/// Runs `command` on a multi-threaded runtime until it ends, cancelling its
/// token on SIGINT or SIGTERM.
pub fn until_signal<F, Fut, E>(command: F) -> Result<(), Exit>
where
    F: FnOnce(CancellationToken) -> Fut,
    Fut: Future<Output = Result<(), E>>,
    E: Into<anyhow::Error>,
{
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
        .map_err(|err| failure(anyhow::Error::new(err).context("start the async runtime")))?;
    runtime.block_on(async {
        let shutdown = CancellationToken::new();
        let mut interrupt = signal(SignalKind::interrupt())
            .map_err(|err| failure(anyhow::Error::new(err).context("listen for SIGINT")))?;
        let mut terminate = signal(SignalKind::terminate())
            .map_err(|err| failure(anyhow::Error::new(err).context("listen for SIGTERM")))?;
        let on_signal = shutdown.clone();
        tokio::spawn(async move {
            tokio::select! {
                _ = interrupt.recv() => {}
                _ = terminate.recv() => {}
            }
            tracing::info!("shutting down");
            on_signal.cancel();
        });
        command(shutdown).await.map_err(failure)
    })
}
