//! The `meridian-builder` command on a builder: builds Meridian's
//! deployments with BuildKit.

use std::process::ExitCode;

use clap::{Parser, Subcommand};
use meridian_proto::runtime::init_tracing;

use super::{Exit, config, exit_code, print, until_signal};
use crate::{build, version};

const BINARY: &str = "meridian-builder";

/// Builds Meridian's deployments with BuildKit.
#[derive(Debug, Parser)]
#[command(name = BINARY, version = version())]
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
    /// BUILDKIT_HOST, MERIDIAN_REGISTRY and MERIDIAN_REGISTRY_LOCK.
    Run,
    /// Print the version.
    Version,
}

/// Runs `meridian-builder` on the process's arguments: the exit code is the
/// command's.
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
            if settings.meridian.is_plain_http() {
                tracing::warn!(
                    "MERIDIAN_URL is plain http: the token and every build log cross the network unencrypted. Use https://, or keep Meridian on a network you trust, such as a VPN or tailnet"
                );
            }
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
