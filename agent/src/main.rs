//! Meridian's read-only observer on every server. It lists the server's
//! Meridian containers through the Docker API and posts a snapshot of them
//! to Meridian on a jittered interval. While someone has the server's page
//! open it streams live stats over an outbound WebSocket, and with
//! `MERIDIAN_LOGS` on, the logs someone is reading. With `MERIDIAN_LOGS` on,
//! and while Meridian asks, it also ships metrics, logs and requests for
//! Meridian's history.

mod backoff;
mod collect;
mod config;
mod containers;
mod docker;
mod host;
mod http;
mod hub;
mod live;
mod report;
mod reporter;
mod snapshot;

use std::io::{self, Write as _};
use std::process::ExitCode;
use std::time::Duration;

use anyhow::Context as _;
use clap::Parser;
use tokio::signal::unix::{SignalKind, signal};
use tokio_util::sync::CancellationToken;
use tracing_subscriber::EnvFilter;

use crate::config::Config;
use crate::docker::Docker;
use crate::hub::StatsHub;
use crate::report::report;
use crate::reporter::Reporter;

/// Set at build time from the image's `VERSION`.
pub const VERSION: &str = match option_env!("MERIDIAN_VERSION") {
    Some(version) => version,
    None => "dev",
};

/// The live line may take this long to say goodbye; shutdown never waits
/// longer for it.
const LIVE_GOODBYE: Duration = Duration::from_secs(2);

#[derive(Debug, Parser)]
#[command(version = VERSION, about)]
struct Cli {
    /// Collect one snapshot, print it to stdout and exit without posting.
    #[arg(long)]
    print: bool,
}

fn main() -> ExitCode {
    let cli = Cli::parse();
    tracing_subscriber::fmt()
        .json()
        .flatten_event(true)
        .with_current_span(false)
        .with_span_list(false)
        .with_env_filter(
            EnvFilter::try_from_default_env().unwrap_or_else(|_| EnvFilter::new("info")),
        )
        .with_writer(io::stderr)
        .init();
    meridian_proto::pin::install_provider();

    let config = match Config::from_env(!cli.print) {
        Ok(config) => config,
        Err(err) => {
            tracing::error!(error = report(&err), "invalid configuration");
            return ExitCode::from(2);
        }
    };
    let docker = match Docker::connect(&config.docker_host) {
        Ok(docker) => docker,
        Err(err) => {
            tracing::error!(error = report(&err), "invalid DOCKER_HOST");
            return ExitCode::from(2);
        }
    };
    match run(cli.print, config, docker) {
        Ok(code) => code,
        Err(err) => {
            tracing::error!(error = format!("{err:#}"), "meridian agent failed");
            ExitCode::FAILURE
        }
    }
}

fn run(print_only: bool, config: Config, docker: Docker) -> anyhow::Result<ExitCode> {
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
        .context("start the async runtime")?;
    runtime.block_on(async {
        if print_only {
            return print(config, docker).await;
        }
        let shutdown = CancellationToken::new();
        let mut interrupt = signal(SignalKind::interrupt()).context("listen for SIGINT")?;
        let mut terminate = signal(SignalKind::terminate()).context("listen for SIGTERM")?;
        let on_signal = shutdown.clone();
        tokio::spawn(async move {
            tokio::select! {
                _ = interrupt.recv() => {}
                _ = terminate.recv() => {}
            }
            on_signal.cancel();
        });
        serve(config, docker, shutdown).await?;
        Ok(ExitCode::SUCCESS)
    })
}

/// `--print`: one snapshot on stdout.
async fn print(config: Config, docker: Docker) -> anyhow::Result<ExitCode> {
    let reporter = Reporter::new(config, docker, None).context("build the HTTP client")?;
    match reporter.snapshot().await {
        Ok(mut body) => {
            body.push(b'\n');
            io::stdout()
                .write_all(&body)
                .context("write the snapshot")?;
            Ok(ExitCode::SUCCESS)
        }
        Err(err) => {
            tracing::error!(error = report(&err), "snapshot failed");
            Ok(ExitCode::FAILURE)
        }
    }
}

async fn serve(config: Config, docker: Docker, shutdown: CancellationToken) -> anyhow::Result<()> {
    tracing::info!(
        version = VERSION,
        url = config.url,
        interval = meridian_proto::duration::format_duration(config.interval),
        machine_id = config.machine_id,
        hostname = config.hostname,
        live = config.live,
        logs = config.logs,
        "meridian agent starting"
    );
    if config.is_plain_http() {
        tracing::warn!(
            url = config.url,
            "MERIDIAN_URL is plain http: the token and every report cross the network unencrypted. Use https://, or keep Meridian on a network you trust, such as a VPN or tailnet"
        );
    }

    let hub = StatsHub::new(docker.clone());
    let live = if config.live {
        Some(
            live::start(&config, docker.clone(), hub.clone(), shutdown.clone())
                .context("start the live line")?,
        )
    } else {
        if config.logs {
            tracing::warn!(
                "MERIDIAN_LOGS is on but MERIDIAN_LIVE is off: live log tailing rides the live line, so it is off; logs are still collected for history while Meridian asks"
            );
        }
        None
    };
    let (collection, collecting) = if config.logs {
        let (collection, task) = collect::start(&config, docker.clone(), hub, shutdown.clone())
            .await
            .context("start collection")?;
        (Some(collection), Some(task))
    } else {
        (None, None)
    };

    Reporter::new(config, docker, collection)
        .context("build the HTTP client")?
        .run(shutdown)
        .await;

    if let Some(live) = live {
        // Let the live line say goodbye, but never hold up shutdown.
        let _ = tokio::time::timeout(LIVE_GOODBYE, live).await;
    }
    if let Some(collecting) = collecting {
        // Saves the shipped positions.
        collecting.await.context("collection")?;
    }
    tracing::info!("meridian agent stopped");
    Ok(())
}
