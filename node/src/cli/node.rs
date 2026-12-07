//! The `meridian-node` command on every server: keeps the server's
//! containers as Meridian wants them, keeps its firewall, and observes the
//! server for Meridian.

use std::process::ExitCode;

use anyhow::Context as _;
use clap::{Parser, Subcommand};
use meridian_proto::runtime::init_tracing;
use tokio_util::sync::CancellationToken;

use super::{Exit, config, exit_code, print, until_signal};
use crate::agent::{self, Agent};
use crate::{docker, meridian, node, version};

const BINARY: &str = "meridian-node";

/// Keeps this server's containers as Meridian wants them, keeps its
/// firewall, and observes the server for Meridian.
#[derive(Debug, Parser)]
#[command(name = BINARY, version = version())]
struct Cli {
    #[command(subcommand)]
    command: Command,
}

#[derive(Debug, Subcommand)]
enum Command {
    /// Keep this server's containers as Meridian wants them, and run the
    /// agent. Reads MERIDIAN_URL, MERIDIAN_TOKEN, MERIDIAN_PROXY_IMAGE,
    /// MERIDIAN_NODE_IMAGE, MERIDIAN_TAILNET_NAME and MERIDIAN_LABELS.
    Run,
    /// Run the private DNS, which `run` starts in a container of its own.
    Dns,
    /// Print the version.
    Version,
}

/// Runs `meridian-node` on the process's arguments: the exit code is the
/// command's.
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
                "meridian-node: {} starting, polling {}",
                version(),
                settings.meridian.url
            );
            until_signal(|shutdown| run(settings, agent, shutdown))
        }
    }
}

/// A warning when the token and every report would cross the network in
/// the clear.
fn warn_if_plain(server: &meridian::Config) {
    if server.is_plain_http() {
        tracing::warn!(
            "MERIDIAN_URL is plain http: the token and every report cross the network unencrypted. Use https://, or keep Meridian on a network you trust, such as a VPN or tailnet"
        );
    }
}

/// The node and the agent side by side until `shutdown`, on one connection
/// to Docker. Whichever stops first stops the other, so a failure in either
/// ends the process and systemd starts both again.
async fn run(
    config: node::Config,
    agent: agent::Config,
    shutdown: CancellationToken,
) -> anyhow::Result<()> {
    let docker = docker::connect().await?;
    let agent = Agent::new(agent, config.meridian.clone(), docker.clone());
    let stop = shutdown.child_token();
    let mut observing = tokio::spawn(agent.run(stop.clone()));
    let deploying = node::run(config, docker, stop.clone());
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
    deployed?;
    observed.context("the agent panicked")?
}
