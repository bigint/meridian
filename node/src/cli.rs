use std::io::{self, Write as _};
use std::process::ExitCode;
use std::time::Duration;

use anyhow::Context as _;
use clap::{Parser, Subcommand};
use meridian_proto::runtime::{EXIT_CONFIG, init_tracing, report, shutdown_signal};
use tokio_util::sync::CancellationToken;

use crate::agent::{self, Agent};
use crate::link::Link;
use crate::{docker, node, version};

const BINARY: &str = "meridian-node";
const LINK_GOODBYE: Duration = Duration::from_secs(2);

/// Keeps this server's containers and firewall as Meridian wants them, and observes the server.
#[derive(Debug, Parser)]
#[command(name = BINARY, version = version())]
struct Cli {
    #[command(subcommand)]
    command: Command,
}

#[derive(Debug, Subcommand)]
enum Command {
    /// Keep this server's containers as Meridian wants them, and run the agent. Reads MERIDIAN_URL, MERIDIAN_TOKEN, MERIDIAN_PROXY_IMAGE, MERIDIAN_NODE_IMAGE and MERIDIAN_LABELS.
    Run,
    /// Run the private DNS, which `run` starts in a container of its own.
    Dns,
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
        Command::Dns => {
            init_tracing("info");
            tracing::info!("meridian-node dns: {} starting", version());
            until_signal(|shutdown| async move {
                node::dns(shutdown).await;
                Ok::<(), anyhow::Error>(())
            })
        }
        Command::Run => {
            let settings = node::Config::from_env().map_err(config)?;
            let agent = agent::Config::from_env().map_err(config)?;
            init_tracing("info");
            tracing::info!(
                "meridian-node: {} starting, Meridian at {}",
                version(),
                settings.meridian.url
            );
            until_signal(|shutdown| run(settings, agent, shutdown))
        }
    }
}

/// Runs the node and the agent, and the link to Meridian they share; whichever of the node and the
/// agent stops first stops the other, so systemd starts both again.
async fn run(
    config: node::Config,
    agent: agent::Config,
    shutdown: CancellationToken,
) -> anyhow::Result<()> {
    let docker = docker::connect().await?;
    let (live, leases) = agent::line();
    let (link, latest) =
        Link::new(&config.meridian, &agent.machine_id, live).context("TLS for the link")?;
    let agent = Agent::new(agent, config.meridian.clone(), &docker, leases);
    let stop = shutdown.child_token();
    let linking = tokio::spawn(link.run(stop.clone()));
    let mut observing = tokio::spawn(agent.run(stop.clone()));
    let deploying = node::run(config, docker, latest, stop.clone());
    tokio::pin!(deploying);
    let (deployed, observed) = tokio::select! {
        deployed = &mut deploying => {
            stop.cancel();
            (deployed, observing.await)
        }
        observed = &mut observing => {
            stop.cancel();
            (deploying.await, observed)
        }
    };
    // Let the link say goodbye, but never hold up shutdown.
    let _ = tokio::time::timeout(LINK_GOODBYE, linking).await;
    deployed?;
    observed.context("the agent panicked")?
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
