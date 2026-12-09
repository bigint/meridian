use std::process::ExitCode;
use std::time::Duration;

use anyhow::Context as _;
use clap::{Parser, Subcommand};
use meridian_proto::runtime::init_tracing;
use tokio_util::sync::CancellationToken;

use super::{Exit, config, exit_code, print, until_signal};
use crate::agent::{self, Agent};
use crate::link::Link;
use crate::{docker, meridian, node, version};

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
            warn_if_plain(&settings.meridian);
            tracing::info!(
                "meridian-node: {} starting, Meridian at {}",
                version(),
                settings.meridian.url
            );
            until_signal(|shutdown| run(settings, agent, shutdown))
        }
    }
}

fn warn_if_plain(server: &meridian::Config) {
    if server.is_plain_http() {
        tracing::warn!(
            "MERIDIAN_URL is plain http: the token and every report cross the network unencrypted. Use https://, or keep Meridian on a network you trust, such as a VPN"
        );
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
    let agent = Agent::new(agent, config.meridian.clone(), docker.clone(), leases);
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
