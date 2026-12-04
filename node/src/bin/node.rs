//! The `meridian-node` command on every server: keeps the server's
//! containers as Meridian wants them, runs its part of the mesh, and
//! observes the server for Meridian.

use std::ffi::OsString;
use std::process::ExitCode;
use std::time::Duration;

use anyhow::Context as _;
use clap::{Args, Parser, Subcommand};
use meridian_node::agent::{self, Agent};
use meridian_node::cli::{
    Exit, Rest, checked_interval, exit_code, failure, init_tracing, no_command, print,
    unknown_command, until_signal, usage,
};
use meridian_node::docker::{self, DockerHost};
use meridian_node::{VERSION, meridian, mesh, node};
use meridian_proto::duration::{format_duration, parse_go_duration};
use tokio_util::sync::CancellationToken;

const BINARY: &str = "meridian-node";

/// What `meridian-node`, `meridian-node help` and an unknown command print,
/// word for word.
const USAGE: &str = "\
usage: meridian-node <command> [flags]

commands:
  run [--interval 5s]  (env: MERIDIAN_URL, MERIDIAN_TOKEN, MERIDIAN_PIN, MERIDIAN_PROXY_IMAGE, MERIDIAN_CLOUDFLARED_IMAGE, DOCKER_HOST, MERIDIAN_NODE_STATE, MERIDIAN_MESH_KEY, and the agent's) keep this server's containers as Meridian wants them, and run the agent
  agent [--print]      (env: MERIDIAN_URL, MERIDIAN_TOKEN, MERIDIAN_PIN, DOCKER_HOST, MERIDIAN_INTERVAL, MERIDIAN_LABELS, MERIDIAN_LIVE, MERIDIAN_LOGS, MERIDIAN_STATE_DIR) only observe this server for Meridian; --print prints one snapshot
  mesh-key             (env: MERIDIAN_MESH_KEY) print this server's WireGuard public key, making the key once
  version
";

#[derive(Debug, Parser)]
#[command(
    name = "meridian-node",
    // `-h`, `--help` and `help` print USAGE as it is.
    help_template = USAGE,
    disable_version_flag = true
)]
struct Cli {
    #[command(subcommand)]
    command: Option<Command>,
}

#[derive(Debug, Subcommand)]
enum Command {
    /// Keep this server's containers as Meridian wants them.
    Run(RunArgs),
    /// Only observe this server for Meridian.
    Agent(AgentArgs),
    /// Print this server's WireGuard public key, making the key once.
    MeshKey(Rest),
    /// Print the version.
    Version(Rest),
    #[command(external_subcommand)]
    Unknown(Vec<OsString>),
}

#[derive(Debug, Args)]
struct RunArgs {
    /// How often to poll Meridian.
    #[arg(long, default_value = "5s", value_parser = parse_go_duration)]
    interval: Duration,
    #[command(flatten)]
    rest: Rest,
}

#[derive(Debug, Args)]
struct AgentArgs {
    /// Print one snapshot to stdout and exit without posting.
    #[arg(long)]
    print: bool,
    #[command(flatten)]
    rest: Rest,
}

fn main() -> ExitCode {
    meridian_proto::pin::install_provider();
    exit_code(BINARY, dispatch(Cli::parse()))
}

fn dispatch(cli: Cli) -> Result<(), Exit> {
    let Some(command) = cli.command else {
        return Err(no_command(USAGE));
    };
    match command {
        Command::Version(_) => print(VERSION),
        Command::Unknown(args) => Err(unknown_command(USAGE, &args)),
        Command::MeshKey(Rest { rest }) => {
            if !rest.is_empty() {
                return Err(usage(anyhow::anyhow!("mesh-key takes no arguments")));
            }
            let key = mesh::public_key(&mesh::key_path_from_env()).map_err(failure)?;
            print(&key)
        }
        Command::Run(args) => {
            let interval = checked_interval(args.interval, &args.rest)?;
            let config = node::Config::from_env(interval).map_err(usage)?;
            let agent = agent::Config::from_env().map_err(usage)?;
            init_tracing();
            warn_if_plain(&config.meridian);
            tracing::info!(
                "meridian-node: {VERSION} starting, polling {} every {}",
                config.meridian.url,
                format_duration(interval)
            );
            until_signal(|shutdown| run(config, agent, shutdown))
        }
        Command::Agent(AgentArgs {
            print: print_only,
            rest,
        }) => {
            if let Some(arg) = rest.rest.first() {
                return Err(usage(anyhow::anyhow!("unexpected argument {arg:?}")));
            }
            let host = DockerHost::from_env().map_err(usage)?;
            let config = agent::Config::from_env().map_err(usage)?;
            if print_only {
                init_tracing();
                return until_signal(|_| async move {
                    agent::print(config, docker::connect(&host).await?).await
                });
            }
            let server = meridian::Config::from_env().map_err(usage)?;
            init_tracing();
            warn_if_plain(&server);
            tracing::info!("meridian-node: {VERSION} starting, as the agent only");
            until_signal(|shutdown| async move {
                let docker = docker::connect(&host).await?;
                Agent::new(config, server, docker).run(shutdown).await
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
