use std::io::{self, Write as _};
use std::process::ExitCode;

use clap::{Parser, Subcommand};
use meridian_proto::runtime::{EXIT_CONFIG, init_tracing, report, shutdown_signal, version};
use tokio_util::sync::CancellationToken;

use crate::build;

const BINARY: &str = "meridian-builder";

/// Builds Meridian's deployments with BuildKit.
#[derive(Debug, Parser)]
#[command(name = BINARY, version = version())]
struct Cli {
    #[command(subcommand)]
    command: Command,
}

#[derive(Debug, Subcommand)]
enum Command {
    /// Build Meridian's deployments. Reads MERIDIAN_URL, MERIDIAN_TOKEN, BUILDKIT_HOST, MERIDIAN_REGISTRY and MERIDIAN_REGISTRY_LOCK.
    Run,
    /// Print the version.
    Version,
}

pub fn main() -> ExitCode {
    meridian_proto::tls::install_provider();
    exit_code(BINARY, dispatch(&Cli::parse()))
}

fn dispatch(cli: &Cli) -> Result<(), Exit> {
    match cli.command {
        Command::Version => print(version()),
        Command::Run => {
            let settings = build::Config::from_env().map_err(config)?;
            init_tracing("info");
            tracing::info!(
                "meridian-builder: {} starting, BuildKit at {}, asking {}",
                version(),
                settings.buildkit_host,
                settings.meridian.url
            );
            until_signal(|shutdown| build::run(settings, shutdown))
        }
    }
}

enum Exit {
    /// A wrong setting, which starting again won't fix: exits 78.
    Config(anyhow::Error),
    Failure(anyhow::Error),
}

fn config(err: impl Into<anyhow::Error>) -> Exit {
    Exit::Config(err.into())
}

fn failure(err: impl Into<anyhow::Error>) -> Exit {
    Exit::Failure(err.into())
}

fn exit_code(binary: &str, result: Result<(), Exit>) -> ExitCode {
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

fn print(line: &str) -> Result<(), Exit> {
    writeln!(io::stdout(), "{line}").map_err(failure)
}

fn until_signal<F, Fut, E>(command: F) -> Result<(), Exit>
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
