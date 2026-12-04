//! The `kaji` command on Meridian's servers. Usage errors exit 2, failures
//! exit 1, both after `kaji: <error>` on stderr.

use std::ffi::OsString;
use std::io::{self, IsTerminal as _, Write as _};
use std::process::ExitCode;
use std::time::Duration;

use clap::{Args, Parser, Subcommand};
use kaji::{VERSION, build, mesh, node};
use meridian_proto::duration::{format_duration, parse_go_duration};
use tokio::signal::unix::{SignalKind, signal};
use tokio_util::sync::CancellationToken;
use tracing_subscriber::EnvFilter;

/// What `kaji`, `kaji help` and an unknown command print, word for word.
const USAGE: &str = "\
usage: kaji <command> [flags]

commands:
  node [--interval 5s]   (env: MERIDIAN_URL, MERIDIAN_TOKEN, MERIDIAN_PIN, KAJI_TORII_IMAGE, KAJI_CLOUDFLARED_IMAGE, DOCKER_HOST, KAJI_NODE_STATE, KAJI_MESH_KEY)
  build [--interval 3s]  (env: MERIDIAN_URL, MERIDIAN_TOKEN, MERIDIAN_PIN, BUILDKIT_HOST, KAJI_BUILD_DIR) build Meridian's deployments on a builder
  mesh-key               (env: KAJI_MESH_KEY) print this server's WireGuard public key, making the key once
  version
";

const EXIT_USAGE: u8 = 2;

#[derive(Debug, Parser)]
#[command(
    name = "kaji",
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
    Node(NodeArgs),
    /// Build Meridian's deployments on a builder.
    Build(BuildArgs),
    /// Print this server's WireGuard public key, making the key once.
    MeshKey(Rest),
    /// Print the version.
    Version(Rest),
    #[command(external_subcommand)]
    Unknown(Vec<OsString>),
}

#[derive(Debug, Args)]
struct NodeArgs {
    /// How often to poll Meridian.
    #[arg(long, default_value = "5s", value_parser = parse_go_duration)]
    interval: Duration,
    #[command(flatten)]
    rest: Rest,
}

#[derive(Debug, Args)]
struct BuildArgs {
    /// How often to ask Meridian for a build.
    #[arg(long, default_value = "3s", value_parser = parse_go_duration)]
    interval: Duration,
    #[command(flatten)]
    rest: Rest,
}

/// Arguments a command takes none of, kept so the error is Go's own.
#[derive(Debug, Args)]
struct Rest {
    #[arg(hide = true)]
    rest: Vec<String>,
}

/// How a command failed: a usage error exits 2, anything else 1.
enum Exit {
    Usage(anyhow::Error),
    Failure(anyhow::Error),
}

fn usage(err: impl Into<anyhow::Error>) -> Exit {
    Exit::Usage(err.into())
}

fn failure(err: impl Into<anyhow::Error>) -> Exit {
    Exit::Failure(err.into())
}

fn main() -> ExitCode {
    meridian_proto::pin::install_provider();
    match dispatch(Cli::parse()) {
        Ok(()) => ExitCode::SUCCESS,
        Err(Exit::Usage(err)) => {
            eprintln!("kaji: {err:#}");
            ExitCode::from(EXIT_USAGE)
        }
        Err(Exit::Failure(err)) => {
            eprintln!("kaji: {err:#}");
            ExitCode::FAILURE
        }
    }
}

fn dispatch(cli: Cli) -> Result<(), Exit> {
    let Some(command) = cli.command else {
        eprint!("{USAGE}");
        return Err(usage(anyhow::anyhow!("no command")));
    };
    match command {
        Command::Version(_) => print(VERSION),
        Command::Unknown(args) => {
            eprint!("{USAGE}");
            let name = args.first().map(|name| name.to_string_lossy());
            Err(usage(anyhow::anyhow!(
                "unknown command {:?}",
                name.unwrap_or_default()
            )))
        }
        Command::MeshKey(Rest { rest }) => {
            if !rest.is_empty() {
                return Err(usage(anyhow::anyhow!("mesh-key takes no arguments")));
            }
            let key = mesh::public_key(&mesh::key_path_from_env()).map_err(failure)?;
            print(&key)
        }
        Command::Node(args) => {
            let interval = checked_interval(args.interval, &args.rest)?;
            let config = node::Config::from_env(interval).map_err(usage)?;
            init_tracing();
            if config.meridian.is_plain_http() {
                tracing::warn!(
                    "MERIDIAN_URL is plain http: the token and every report cross the network unencrypted. Use https://, or keep Meridian on a network you trust, such as a VPN or tailnet"
                );
            }
            tracing::info!(
                "kaji node: {VERSION} starting, polling {} every {}",
                config.meridian.url,
                format_duration(interval)
            );
            until_signal(|shutdown| node::run(config, shutdown))
        }
        Command::Build(args) => {
            let interval = checked_interval(args.interval, &args.rest)?;
            let config = build::Config::from_env(interval).map_err(usage)?;
            init_tracing();
            if config.meridian.is_plain_http() {
                tracing::warn!(
                    "MERIDIAN_URL is plain http: the token and every build log cross the network unencrypted. Use https://, or keep Meridian on a network you trust, such as a VPN or tailnet"
                );
            }
            tracing::info!(
                "kaji build: {VERSION} starting, BuildKit at {}, asking {} every {}",
                config.buildkit_host,
                config.meridian.url,
                format_duration(interval)
            );
            until_signal(|shutdown| build::run(config, shutdown))
        }
    }
}

/// `line` and a newline on stdout.
fn print(line: &str) -> Result<(), Exit> {
    writeln!(io::stdout(), "{line}").map_err(failure)
}

/// The interval, when it is positive and nothing else was given.
fn checked_interval(interval: Duration, rest: &Rest) -> Result<Duration, Exit> {
    if let Some(arg) = rest.rest.first() {
        return Err(usage(anyhow::anyhow!("unexpected argument {arg:?}")));
    }
    if interval.is_zero() {
        return Err(usage(anyhow::anyhow!(
            "--interval must be positive (got {})",
            format_duration(interval)
        )));
    }
    Ok(interval)
}

/// Logs go to stderr, as Docker collects them, in color only on a
/// terminal; `RUST_LOG` filters them.
fn init_tracing() {
    tracing_subscriber::fmt()
        .with_writer(io::stderr)
        .with_ansi(io::stderr().is_terminal())
        .with_target(false)
        .with_env_filter(
            EnvFilter::try_from_default_env().unwrap_or_else(|_| EnvFilter::new("info")),
        )
        .init();
}

/// Runs `command` on a multi-threaded runtime until it ends, cancelling its
/// token on SIGINT or SIGTERM.
fn until_signal<F, Fut, E>(command: F) -> Result<(), Exit>
where
    F: FnOnce(CancellationToken) -> Fut,
    Fut: Future<Output = Result<(), E>>,
    E: std::error::Error + Send + Sync + 'static,
{
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
        .map_err(|err| failure(anyhow::Error::new(err).context("start the async runtime")))?;
    runtime.block_on(async {
        let shutdown = CancellationToken::new();
        let mut interrupt = signal(SignalKind::interrupt())
            .map_err(|err| failure(anyhow::Error::new(err).context("listen for SIGINT")))?;
        let mut terminate = signal(SignalKind::terminate())
            .map_err(|err| failure(anyhow::Error::new(err).context("listen for SIGTERM")))?;
        let on_signal = shutdown.clone();
        tokio::spawn(async move {
            tokio::select! {
                _ = interrupt.recv() => {}
                _ = terminate.recv() => {}
            }
            tracing::info!("shutting down");
            on_signal.cancel();
        });
        command(shutdown).await.map_err(failure)
    })
}
