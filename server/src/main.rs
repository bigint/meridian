//! `meridian`: serves Meridian (the API, and the Next.js server it starts,
//! supervises and reverse-proxies to), and the commands run beside it.
//!
//! ```text
//! meridian                              serve
//! meridian setup-code                   print the code that opens first run
//! meridian join-token --roles R[,R...]  make a join token and print it
//! meridian openapi                      print the API's openapi.yaml
//! ```
//!
//! The log goes to stdout; a command's errors go to stderr, so
//! `$(meridian setup-code)` never captures one as the code.

use std::fs::Permissions;
use std::io::{self, IsTerminal as _, Write as _};
use std::net::{Ipv4Addr, Ipv6Addr};
use std::os::unix::fs::PermissionsExt as _;
use std::process::ExitCode;
use std::time::Duration;

use anyhow::Context as _;
use clap::{Parser, Subcommand};
use meridian_server::api::{self, AppState};
use meridian_server::config::{self, Config};
use meridian_server::store::{self, Store};
use meridian_server::tasks::Tasks;
use meridian_server::{
    auth, clickhouse, cloudflare, github, ingest, join, live, scheduler, telemetry, web,
};
use tokio::net::TcpListener;
use tokio::signal::unix::{SignalKind, signal};
use tokio_util::sync::CancellationToken;
use tracing::level_filters::LevelFilter;
use tracing_subscriber::filter::Targets;
use tracing_subscriber::prelude::*;

mod listen;

#[global_allocator]
static GLOBAL: mimalloc::MiMalloc = mimalloc::MiMalloc;

/// How long requests, and then each group of background tasks, get to
/// finish at shutdown.
const SHUTDOWN_TIMEOUT: Duration = Duration::from_secs(10);
/// The log target that is written whatever the level: the setup code is how
/// the owner gets in.
const ANNOUNCE: &str = "announce";

#[derive(Parser)]
#[command(
    name = "meridian",
    version,
    about = "Meridian, a self-hosted platform for your apps"
)]
struct Cli {
    #[command(subcommand)]
    command: Option<Command>,
}

#[derive(Subcommand)]
enum Command {
    /// Serve Meridian (the default).
    Serve,
    /// Print the code that opens first run.
    SetupCode,
    /// Make a one-time token for a server joining with these roles and
    /// print it. The installer uses it for the control server.
    JoinToken {
        /// The server's roles, comma-separated: control, builder, node.
        #[arg(long, value_name = "R[,R...]")]
        roles: String,
    },
    /// Print the API's description, openapi.yaml.
    Openapi,
}

fn main() -> ExitCode {
    match Cli::parse().command.unwrap_or(Command::Serve) {
        Command::Serve => serve_command(),
        Command::SetupCode => setup_code(),
        Command::JoinToken { roles } => join_token(&roles),
        Command::Openapi => openapi(),
    }
}

/// `meridian setup-code`: only `MERIDIAN_SECRET_KEY` matters.
fn setup_code() -> ExitCode {
    let secret = std::env::var("MERIDIAN_SECRET_KEY").unwrap_or_default();
    if secret.is_empty() {
        eprintln!("meridian: MERIDIAN_SECRET_KEY is required");
        return ExitCode::FAILURE;
    }
    print_line(&auth::setup_code(&secret))
}

/// `meridian join-token --roles R[,R...]`, beside the server: only
/// `MERIDIAN_DATA_DIR` matters.
fn join_token(roles: &str) -> ExitCode {
    let words: Vec<&str> = roles.split(',').collect();
    let roles = match join::valid_roles(&words) {
        Ok(roles) => roles,
        Err(err) => {
            eprintln!("meridian: {err}");
            return ExitCode::from(2);
        }
    };
    let made = block_on(async {
        let path = config::data_dir_from_env().join(config::DATABASE_FILE);
        let store = Store::open(&path).await?;
        let token = join::create_token(&store, &roles, store::now()).await;
        store.close().await;
        anyhow::Ok(token?)
    });
    match made.and_then(|made| made) {
        Ok(token) => print_line(&token),
        Err(err) => {
            eprintln!("meridian: {err:#}");
            ExitCode::FAILURE
        }
    }
}

/// `meridian openapi`.
fn openapi() -> ExitCode {
    match api::openapi().to_yaml() {
        Ok(yaml) => match io::stdout().write_all(yaml.as_bytes()) {
            Ok(()) => ExitCode::SUCCESS,
            Err(err) => {
                eprintln!("meridian: write the document: {err}");
                ExitCode::FAILURE
            }
        },
        Err(err) => {
            eprintln!("meridian: make the document: {err}");
            ExitCode::FAILURE
        }
    }
}

/// `meridian` and `meridian serve`: serves until SIGINT or SIGTERM.
fn serve_command() -> ExitCode {
    let config = match Config::from_env() {
        Ok(config) => config,
        Err(err) => {
            init_logging(LevelFilter::INFO);
            tracing::error!(error = %err, "can't start");
            return ExitCode::FAILURE;
        }
    };
    init_logging(config.log_level);
    // reqwest is built without a crypto provider: ring is the process's.
    let _ = rustls::crypto::ring::default_provider().install_default();
    match block_on(serve(config)).and_then(|served| served) {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) => {
            tracing::error!(error = format!("{err:#}"), "stopped");
            ExitCode::FAILURE
        }
    }
}

/// Text lines on stdout at `level` for Meridian's own targets and at most
/// info for its libraries'; the announce target always.
fn init_logging(level: LevelFilter) {
    let filter = Targets::new()
        .with_default(level.min(LevelFilter::INFO))
        .with_target("meridian", level)
        .with_target(ANNOUNCE, LevelFilter::INFO);
    tracing_subscriber::registry()
        .with(
            tracing_subscriber::fmt::layer()
                .with_writer(io::stdout)
                // Colour only for a person at a terminal, not journald or
                // docker logs.
                .with_ansi(io::stdout().is_terminal())
                .with_target(false),
        )
        .with(filter)
        .init();
}

/// Opens the store, serves, and closes the store however serving ended.
async fn serve(config: Config) -> anyhow::Result<()> {
    tokio::fs::create_dir_all(&config.data_dir)
        .await
        .context("create data directory")?;
    tokio::fs::set_permissions(&config.data_dir, Permissions::from_mode(0o700))
        .await
        .context("restrict data directory")?;
    let store = Store::open(&config.database_path()).await?;
    let served = serve_with(config, store.clone()).await;
    store.close().await;
    served
}

/// Runs until SIGINT or SIGTERM, then stops the scheduler, stops accepting,
/// lets requests finish for up to [`SHUTDOWN_TIMEOUT`], and stops the
/// background tasks, newest group first. While no user exists it announces
/// the setup code.
async fn serve_with(config: Config, store: Store) -> anyhow::Result<()> {
    let port = config.port;
    let version = config.version.clone();
    let state = AppState::new(config, store).context("start")?;
    if !state.auth.has_user().await.context("look for a user")? {
        tracing::info!(
            target: ANNOUNCE,
            "Meridian setup code: {}",
            state.auth.setup_code()
        );
    }
    github::use_github(
        &state.store,
        state.vault.as_ref(),
        &state.git,
        &state.config,
    )
    .await
    .context("read the GitHub token")?;

    // Groups stop in the reverse of this order: Next.js last.
    let mut tasks = Tasks::new();
    web::spawn(&state, &mut tasks);
    scheduler::spawn(&state, &mut tasks);
    live::spawn(&state, &mut tasks);
    ingest::spawn(&state, &mut tasks);
    cloudflare::spawn(&state, &mut tasks);
    clickhouse::spawn(&state, &mut tasks);
    telemetry::spawn(&state, &mut tasks);

    let mut interrupt = signal(SignalKind::interrupt()).context("listen for SIGINT")?;
    let mut terminate = signal(SignalKind::terminate()).context("listen for SIGTERM")?;

    let listener = listen(port).await.context("listen")?;
    let stop = CancellationToken::new();
    let mut served = tokio::spawn(listen::serve(
        listener,
        api::router(&state),
        stop.clone(),
        SHUTDOWN_TIMEOUT,
    ));
    tracing::info!(port, version, "Meridian is listening");

    tokio::select! {
        result = &mut served => {
            tasks.shutdown(SHUTDOWN_TIMEOUT).await;
            return match result {
                Ok(()) => Err(anyhow::anyhow!("the server stopped")),
                Err(err) => Err(anyhow::Error::from(err).context("serve")),
            };
        }
        _ = interrupt.recv() => {}
        _ = terminate.recv() => {}
    }
    tracing::info!("shutting down");
    // The scheduler stops before requests drain, so no job starts while
    // they finish.
    tasks.cancel("scheduler");
    stop.cancel();
    if let Err(err) = served.await {
        tracing::error!(error = %err, "shut down");
    }
    tasks.shutdown(SHUTDOWN_TIMEOUT).await;
    Ok(())
}

/// Listens on every address on `port`: IPv6 and IPv4 where the host has
/// IPv6, else IPv4.
async fn listen(port: u16) -> io::Result<TcpListener> {
    match TcpListener::bind((Ipv6Addr::UNSPECIFIED, port)).await {
        Ok(listener) => Ok(listener),
        Err(_) => TcpListener::bind((Ipv4Addr::UNSPECIFIED, port)).await,
    }
}

/// Runs `future` on a multi-threaded runtime.
fn block_on<F: Future>(future: F) -> anyhow::Result<F::Output> {
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
        .context("start the async runtime")?;
    Ok(runtime.block_on(future))
}

/// Writes `value` and a newline to stdout.
fn print_line(value: &str) -> ExitCode {
    match writeln!(io::stdout(), "{value}") {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) => {
            eprintln!("meridian: {err}");
            ExitCode::FAILURE
        }
    }
}
