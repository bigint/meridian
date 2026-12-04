//! The `meridian-builder` command on a builder: builds Meridian's
//! deployments with BuildKit.

use std::process::ExitCode;
use std::time::Duration;

use clap::{Args, Parser, Subcommand};
use meridian_node::cli::{Exit, checked_interval, config, exit_code, print, until_signal};
use meridian_node::{VERSION, build};
use meridian_proto::duration::{format_duration, parse_duration};
use meridian_proto::runtime::init_tracing;

const BINARY: &str = "meridian-builder";

/// Builds Meridian's deployments with BuildKit.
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
    /// Build Meridian's deployments. Reads MERIDIAN_URL, MERIDIAN_TOKEN,
    /// MERIDIAN_PIN, BUILDKIT_HOST, MERIDIAN_BUILD_DIR, MERIDIAN_REGISTRY and
    /// MERIDIAN_REGISTRY_LOCK.
    Run(RunArgs),
    /// Print the version.
    Version,
}

#[derive(Debug, Args)]
struct RunArgs {
    /// How often to ask Meridian for a build.
    #[arg(long, default_value = "3s", value_parser = parse_duration)]
    interval: Duration,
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
        Command::Run(args) => {
            let interval = checked_interval(args.interval)?;
            let settings = build::Config::from_env(interval).map_err(config)?;
            init_tracing("info");
            if settings.meridian.is_plain_http() {
                tracing::warn!(
                    "MERIDIAN_URL is plain http: the token and every build log cross the network unencrypted. Use https://, or keep Meridian on a network you trust, such as a VPN or tailnet"
                );
            }
            tracing::info!(
                "meridian-builder: {VERSION} starting, BuildKit at {}, asking {} every {}",
                settings.buildkit_host,
                settings.meridian.url,
                format_duration(interval)
            );
            until_signal(|shutdown| build::run(settings, shutdown))
        }
    }
}
