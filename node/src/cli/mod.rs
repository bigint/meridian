pub mod builder;
pub mod node;

use std::io::{self, Write as _};
use std::process::ExitCode;

use meridian_proto::runtime::{EXIT_CONFIG, report, shutdown_signal};
use tokio_util::sync::CancellationToken;

pub enum Exit {
    /// A wrong setting, which starting again won't fix: exits 78.
    Config(anyhow::Error),
    Failure(anyhow::Error),
}

pub fn config(err: impl Into<anyhow::Error>) -> Exit {
    Exit::Config(err.into())
}

pub fn failure(err: impl Into<anyhow::Error>) -> Exit {
    Exit::Failure(err.into())
}

pub fn exit_code(binary: &str, result: Result<(), Exit>) -> ExitCode {
    let (err, code) = match result {
        Ok(()) => return ExitCode::SUCCESS,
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

pub fn print(line: &str) -> Result<(), Exit> {
    writeln!(io::stdout(), "{line}").map_err(failure)
}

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
