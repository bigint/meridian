//! The `meridian-node` command on every node: keeps the server's containers
//! as Meridian wants them and runs its part of the mesh.

use std::ffi::OsString;
use std::process::ExitCode;
use std::time::Duration;

use clap::{Args, Parser, Subcommand};
use meridian_node::cli::{
    Exit, Rest, checked_interval, exit_code, failure, init_tracing, no_command, print,
    unknown_command, until_signal, usage,
};
use meridian_node::{VERSION, mesh, node};
use meridian_proto::duration::{format_duration, parse_go_duration};

const BINARY: &str = "meridian-node";

/// What `meridian-node`, `meridian-node help` and an unknown command print,
/// word for word.
const USAGE: &str = "\
usage: meridian-node <command> [flags]

commands:
  run [--interval 5s]  (env: MERIDIAN_URL, MERIDIAN_TOKEN, MERIDIAN_PIN, MERIDIAN_PROXY_IMAGE, MERIDIAN_CLOUDFLARED_IMAGE, DOCKER_HOST, MERIDIAN_NODE_STATE, MERIDIAN_MESH_KEY) keep this server's containers as Meridian wants them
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
            init_tracing();
            if config.meridian.is_plain_http() {
                tracing::warn!(
                    "MERIDIAN_URL is plain http: the token and every report cross the network unencrypted. Use https://, or keep Meridian on a network you trust, such as a VPN or tailnet"
                );
            }
            tracing::info!(
                "meridian-node: {VERSION} starting, polling {} every {}",
                config.meridian.url,
                format_duration(interval)
            );
            until_signal(|shutdown| node::run(config, shutdown))
        }
    }
}
