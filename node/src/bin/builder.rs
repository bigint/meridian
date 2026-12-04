//! The `meridian-builder` command on a builder: builds Meridian's
//! deployments with BuildKit.

use std::ffi::OsString;
use std::process::ExitCode;
use std::time::Duration;

use clap::{Args, Parser, Subcommand};
use meridian_node::cli::{
    Exit, Rest, checked_interval, exit_code, init_tracing, no_command, print, unknown_command,
    until_signal, usage,
};
use meridian_node::{VERSION, build};
use meridian_proto::duration::{format_duration, parse_go_duration};

const BINARY: &str = "meridian-builder";

/// What `meridian-builder`, `meridian-builder help` and an unknown command
/// print, word for word.
const USAGE: &str = "\
usage: meridian-builder <command> [flags]

commands:
  run [--interval 3s]  (env: MERIDIAN_URL, MERIDIAN_TOKEN, MERIDIAN_PIN, BUILDKIT_HOST, MERIDIAN_BUILD_DIR) build Meridian's deployments
  version
";

#[derive(Debug, Parser)]
#[command(
    name = "meridian-builder",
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
    /// Build Meridian's deployments.
    Run(RunArgs),
    /// Print the version.
    Version(Rest),
    #[command(external_subcommand)]
    Unknown(Vec<OsString>),
}

#[derive(Debug, Args)]
struct RunArgs {
    /// How often to ask Meridian for a build.
    #[arg(long, default_value = "3s", value_parser = parse_go_duration)]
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
        Command::Run(args) => {
            let interval = checked_interval(args.interval, &args.rest)?;
            let config = build::Config::from_env(interval).map_err(usage)?;
            init_tracing();
            if config.meridian.is_plain_http() {
                tracing::warn!(
                    "MERIDIAN_URL is plain http: the token and every build log cross the network unencrypted. Use https://, or keep Meridian on a network you trust, such as a VPN or tailnet"
                );
            }
            tracing::info!(
                "meridian-builder: {VERSION} starting, BuildKit at {}, asking {} every {}",
                config.buildkit_host,
                config.meridian.url,
                format_duration(interval)
            );
            until_signal(|shutdown| build::run(config, shutdown))
        }
    }
}
