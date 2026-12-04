//! The `meridian-node` command on every server: keeps the server's
//! containers as Meridian wants them, runs its part of the mesh, and
//! observes the server for Meridian.

use std::io;
use std::process::ExitCode;
use std::time::Duration;

use anyhow::Context as _;
use clap::{Args, Parser, Subcommand};
use meridian_node::agent::{self, Agent};
use meridian_node::cli::{Exit, checked_interval, config, exit_code, failure, print, until_signal};
use meridian_node::docker::{self, DockerHost};
use meridian_node::{VERSION, meridian, mesh, node};
use meridian_proto::duration::{format_duration, parse_duration};
use meridian_proto::runtime::{LogFormat, init_tracing, init_tracing_to};
use tokio_util::sync::CancellationToken;

const BINARY: &str = "meridian-node";

/// Keeps this server's containers as Meridian wants them, runs its part of
/// the mesh, and observes the server for Meridian.
#[derive(Debug, Parser)]
#[command(name = BINARY, version = VERSION)]
struct Cli {
    #[command(subcommand)]
    command: Command,
}

#[derive(Debug, Subcommand)]
#[expect(
    clippy::doc_markdown,
    reason = "clap prints these as help, where backticks would show"
)]
enum Command {
    /// Keep this server's containers as Meridian wants them, and run the
    /// agent. Reads MERIDIAN_URL, MERIDIAN_TOKEN, MERIDIAN_PIN,
    /// MERIDIAN_PROXY_IMAGE, MERIDIAN_PROXY_SOCKET, MERIDIAN_CLOUDFLARED_IMAGE,
    /// DOCKER_HOST, MERIDIAN_NODE_STATE, MERIDIAN_MESH_KEY and the agent's
    /// settings.
    Run(RunArgs),
    /// Only observe this server for Meridian. Reads MERIDIAN_URL,
    /// MERIDIAN_TOKEN, MERIDIAN_PIN, DOCKER_HOST, MERIDIAN_INTERVAL,
    /// MERIDIAN_LABELS, MERIDIAN_LIVE, MERIDIAN_LOGS and MERIDIAN_STATE_DIR.
    Agent(AgentArgs),
    /// Print this server's WireGuard public key, making the key once. Reads
    /// MERIDIAN_MESH_KEY.
    MeshKey,
    /// Print the version.
    Version,
}

#[derive(Debug, Args)]
struct RunArgs {
    /// How often to poll Meridian.
    #[arg(long, default_value = "5s", value_parser = parse_duration)]
    interval: Duration,
}

#[derive(Debug, Args)]
struct AgentArgs {
    /// Print one snapshot to stdout and exit without posting.
    #[arg(long)]
    print: bool,
}

#[global_allocator]
static GLOBAL: mimalloc::MiMalloc = mimalloc::MiMalloc;

fn main() -> ExitCode {
    meridian_proto::pin::install_provider();
    exit_code(BINARY, dispatch(Cli::parse()))
}

fn dispatch(cli: Cli) -> Result<(), Exit> {
    match cli.command {
        Command::Version => print(VERSION),
        Command::MeshKey => {
            let key = mesh::public_key(&mesh::key_path_from_env()).map_err(failure)?;
            print(&key)
        }
        Command::Run(args) => {
            let interval = checked_interval(args.interval)?;
            let settings = node::Config::from_env(interval).map_err(config)?;
            let agent = agent::Config::from_env().map_err(config)?;
            init_tracing("info");
            warn_if_plain(&settings.meridian);
            tracing::info!(
                "meridian-node: {VERSION} starting, polling {} every {}",
                settings.meridian.url,
                format_duration(interval)
            );
            until_signal(|shutdown| run(settings, agent, shutdown))
        }
        Command::Agent(AgentArgs { print: print_only }) => {
            let host = DockerHost::from_env().map_err(config)?;
            let settings = agent::Config::from_env().map_err(config)?;
            if print_only {
                // Stdout is the snapshot's.
                init_tracing_to(io::stderr, LogFormat::of(&io::stderr()), "info");
                return until_signal(|_| async move {
                    agent::print(settings, docker::connect(&host).await?).await
                });
            }
            let server = meridian::Config::from_env().map_err(config)?;
            init_tracing("info");
            warn_if_plain(&server);
            tracing::info!("meridian-node: {VERSION} starting, as the agent only");
            until_signal(|shutdown| async move {
                let docker = docker::connect(&host).await?;
                Agent::new(settings, server, docker).run(shutdown).await
            })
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
    let docker = docker::connect(&config.docker).await?;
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
