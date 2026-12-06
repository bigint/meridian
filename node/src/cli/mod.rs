//! The `meridian-node` and `meridian-builder` commands, and what they share:
//! usage errors exit 2, configuration errors 78 and other failures 1, each
//! said in the log once it runs, else as `<binary>: <error>` on stderr.

pub mod builder;
pub mod node;

use std::io::{self, Write as _};
use std::process::ExitCode;
use std::time::Duration;

use meridian_proto::duration::format_duration;
use meridian_proto::runtime::{EXIT_CONFIG, report, shutdown_signal};
use tokio_util::sync::CancellationToken;

const EXIT_USAGE: u8 = 2;

/// How a command failed.
pub enum Exit {
    /// The command line is wrong: exits 2.
    Usage(anyhow::Error),
    /// A setting in the environment is wrong, which starting again won't
    /// fix: exits 78.
    Config(anyhow::Error),
    /// Anything else: exits 1.
    Failure(anyhow::Error),
}

pub fn usage(err: impl Into<anyhow::Error>) -> Exit {
    Exit::Usage(err.into())
}

pub fn config(err: impl Into<anyhow::Error>) -> Exit {
    Exit::Config(err.into())
}

pub fn failure(err: impl Into<anyhow::Error>) -> Exit {
    Exit::Failure(err.into())
}

/// The process's exit code for `result`, after its error, when it failed:
/// in the log once one is set up, else on stderr as `<binary>: <error>`.
pub fn exit_code(binary: &str, result: Result<(), Exit>) -> ExitCode {
    let (err, code) = match result {
        Ok(()) => return ExitCode::SUCCESS,
        Err(Exit::Usage(err)) => (err, ExitCode::from(EXIT_USAGE)),
        Err(Exit::Config(err)) => (err, ExitCode::from(EXIT_CONFIG)),
        Err(Exit::Failure(err)) => (err, ExitCode::FAILURE),
    };
    if tracing::dispatcher::has_been_set() {
        tracing::error!(error = %report(err.as_ref()), "{binary} stopped");
    } else {
        eprintln!("{binary}: {err:#}");
    }
    code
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

/// Runs `command` on a multi-threaded runtime until it ends, cancelling its
/// token on SIGINT or SIGTERM; a second signal exits at once.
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
        let signalled = shutdown_signal()
            .map_err(|err| failure(anyhow::Error::new(err).context("listen for signals")))?;
        let on_signal = shutdown.clone();
        tokio::spawn(async move {
            signalled.await;
            on_signal.cancel();
        });
        command(shutdown).await.map_err(failure)
    })
}
