//! `meridian`: serves Meridian (the API and the built web app), and the
//! commands run beside it.
//!
//! ```text
//! meridian                              serve
//! meridian setup-code                   print the code that opens first run
//! meridian join-token --roles R[,R...]  make a join token and print it
//! meridian reset-password               set the user's password from stdin
//! meridian openapi                      print the API's openapi.yaml
//! meridian healthcheck                  exit 0 when this server's /up says ok
//! ```
//!
//! The log goes to stdout, as every Meridian binary's does; a command's
//! errors go to stderr, so `$(meridian setup-code)` never captures one as
//! the code. A configuration error exits 78 (`EX_CONFIG`), which the
//! installer's units don't restart.

use std::io::{self, BufRead as _, IsTerminal as _, Write as _};
use std::net::{Ipv4Addr, Ipv6Addr};
use std::process::ExitCode;
use std::time::Duration;

use anyhow::Context as _;
use clap::{CommandFactory as _, FromArgMatches as _, Parser, Subcommand};
use meridian_proto::runtime::{ANNOUNCE, EXIT_CONFIG, EXIT_INTERRUPTED, init_tracing};
use tokio::net::TcpListener;
use tokio::signal::unix::{Signal, SignalKind, signal};
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;
use tracing::level_filters::LevelFilter;

use crate::api::AppState;
use crate::auth::AuthError;
use crate::config::Config;
use crate::store::{Store, StoreError};
use crate::tasks::Tasks;

mod agents;
mod api;
mod auth;
mod buildjobs;
mod clickhouse;
mod cloudflare;
mod config;
mod deployments;
mod desired;
mod events;
mod explore;
mod fleet;
mod form;
mod githost;
mod github;
mod history;
mod ingest;
mod join;
mod listen;
mod live;
mod middleware;
mod placement;
mod registry;
mod scheduler;
mod servers;
mod service;
mod store;
mod tasks;
mod telemetry;
mod vault;
mod web;
mod words;

#[global_allocator]
static GLOBAL: mimalloc::MiMalloc = mimalloc::MiMalloc;

/// How long requests get to finish at shutdown.
const DRAIN_TIMEOUT: Duration = Duration::from_secs(10);
/// How long the whole shutdown may take: the drain, then every group of
/// background tasks, within the 30 seconds the container gets to stop.
const SHUTDOWN_TIMEOUT: Duration = Duration::from_secs(25);

#[derive(Parser)]
#[command(
    name = "meridian",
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
    /// Set a new password for the one user and sign out every session: the
    /// way back in for a forgotten password. The password is read from
    /// stdin, asked for twice at a terminal.
    ResetPassword,
    /// Print the API's description, openapi.yaml.
    Openapi,
    /// Ask the server on this machine's `PORT` whether it is up: exit 0
    /// when `/up` answers 200, else 1. The image's health check.
    Healthcheck,
}

fn main() -> ExitCode {
    // The release is known only at run time; `--version` prints it once.
    let version: &'static str = Box::leak(config::version_from_env().into_boxed_str());
    let matches = Cli::command().version(version).get_matches();
    let cli = match Cli::from_arg_matches(&matches) {
        Ok(cli) => cli,
        Err(err) => err.exit(),
    };
    match cli.command.unwrap_or(Command::Serve) {
        Command::Serve => serve_command(),
        Command::SetupCode => setup_code(),
        Command::JoinToken { roles } => join_token(&roles),
        Command::ResetPassword => reset_password(),
        Command::Openapi => openapi(),
        Command::Healthcheck => healthcheck(),
    }
}

/// How long `meridian healthcheck` waits to connect, send and read.
const HEALTHCHECK_TIMEOUT: Duration = Duration::from_secs(5);

/// `meridian healthcheck`: `GET /up` on 127.0.0.1 at `PORT` (3000 when
/// unset, as the server has it). Nothing else of the config matters, so it
/// works without the server's secrets. Plain HTTP/1.1 over a socket: the
/// image has nothing else to ask with.
fn healthcheck() -> ExitCode {
    let port = std::env::var("PORT")
        .ok()
        .and_then(|port| port.trim().parse::<u16>().ok())
        .unwrap_or(3000);
    let up = || -> io::Result<bool> {
        let addr = std::net::SocketAddr::from((Ipv4Addr::LOCALHOST, port));
        let mut stream = std::net::TcpStream::connect_timeout(&addr, HEALTHCHECK_TIMEOUT)?;
        stream.set_read_timeout(Some(HEALTHCHECK_TIMEOUT))?;
        stream.set_write_timeout(Some(HEALTHCHECK_TIMEOUT))?;
        stream.write_all(b"GET /up HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n\r\n")?;
        let mut status = String::new();
        io::BufReader::new(stream).read_line(&mut status)?;
        Ok(status.starts_with("HTTP/1.1 200 "))
    };
    match up() {
        Ok(true) => ExitCode::SUCCESS,
        Ok(false) => ExitCode::FAILURE,
        Err(err) => {
            eprintln!("meridian: healthcheck: {err}");
            ExitCode::FAILURE
        }
    }
}

/// `meridian setup-code`: only `MERIDIAN_SECRET_KEY` matters.
fn setup_code() -> ExitCode {
    match config::secret_key_from_env() {
        Ok(secret) => print_line(&auth::setup_code(&secret)),
        Err(err) => {
            eprintln!("meridian: {err}");
            ExitCode::from(EXIT_CONFIG)
        }
    }
}

/// `meridian join-token --roles R[,R...]`, beside the server: only
/// `MERIDIAN_DATABASE_URL` matters.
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
        let url = config::database_url_from_env()?;
        let store = Store::open(&url).await?;
        let token = async {
            let mut tx = store.write().await?;
            let token = join::create_token(&mut tx, &roles, store::now()).await?;
            tx.commit().await?;
            anyhow::Ok(token)
        }
        .await;
        store.close().await;
        token
    });
    match made.and_then(|made| made) {
        Ok(token) => print_line(&token),
        Err(err) => {
            eprintln!("meridian: {err:#}");
            ExitCode::FAILURE
        }
    }
}

/// `meridian reset-password`, beside the server: only
/// `MERIDIAN_DATABASE_URL` matters. The password comes from stdin, never the
/// command line, where `ps` would show it, and is printed nowhere.
fn reset_password() -> ExitCode {
    let password = match read_new_password() {
        Ok(password) => password,
        Err(err) => {
            eprintln!("meridian: {err:#}");
            return ExitCode::FAILURE;
        }
    };
    let reset = block_on(async {
        let url = config::database_url_from_env()?;
        let store = Store::open(&url).await?;
        let reset = auth::reset_password(&store, password).await;
        store.close().await;
        anyhow::Ok(reset)
    });
    match reset.and_then(|reset| reset) {
        Ok(Ok(user)) => print_line(&format!(
            "Set a new password for {}; every session is signed out.",
            user.email_address
        )),
        Ok(Err(AuthError::Invalid(errors))) => {
            for problem in errors.fields().values().flatten() {
                eprintln!("meridian: the password {problem}");
            }
            ExitCode::from(2)
        }
        Ok(Err(AuthError::NoUser)) => {
            eprintln!(
                "meridian: there is no account yet; open first run with the code from meridian setup-code"
            );
            ExitCode::FAILURE
        }
        Ok(Err(err)) => {
            eprintln!("meridian: {:#}", anyhow::Error::from(err));
            ExitCode::FAILURE
        }
        Err(err) => {
            eprintln!("meridian: {err:#}");
            ExitCode::FAILURE
        }
    }
}

/// The new password. At a terminal it is asked for twice, on stderr, with
/// echo off where `stty` can turn it off; otherwise it is the first line of
/// stdin, as `docker exec -i` pipes it.
fn read_new_password() -> anyhow::Result<String> {
    let stdin = io::stdin();
    if !stdin.is_terminal() {
        return read_secret_line()?
            .context("no password on stdin: pipe one in, or run with docker exec -it");
    }
    let _quiet = Quiet::start();
    eprint!("New password: ");
    let first = read_secret_line()?.context("no password given")?;
    eprint!("\nAgain: ");
    let second = read_secret_line()?.context("no password given")?;
    eprintln!();
    anyhow::ensure!(first == second, "the two passwords don't match");
    Ok(first)
}

/// One line of stdin without its line ending, or `None` at the end of
/// input. Other whitespace is kept, as the sign-in form keeps it.
fn read_secret_line() -> anyhow::Result<Option<String>> {
    let mut line = String::new();
    let read = io::stdin()
        .lock()
        .read_line(&mut line)
        .context("read the password")?;
    if read == 0 {
        return Ok(None);
    }
    if line.ends_with('\n') {
        line.pop();
        if line.ends_with('\r') {
            line.pop();
        }
    }
    Ok(Some(line))
}

/// The terminal's echo, off while this lives, so a typed password isn't
/// shown. Without `stty` it stays on, and the person is told so.
struct Quiet {
    off: bool,
}

impl Quiet {
    fn start() -> Self {
        let off = stty("-echo");
        if !off {
            eprintln!("meridian: can't hide what you type; it will show");
        }
        Self { off }
    }
}

impl Drop for Quiet {
    fn drop(&mut self) {
        if self.off {
            stty("echo");
        }
    }
}

/// Runs `stty` on the terminal on stdin; says whether it worked.
fn stty(setting: &str) -> bool {
    std::process::Command::new("stty")
        .arg(setting)
        .stdin(std::process::Stdio::inherit())
        .status()
        .is_ok_and(|status| status.success())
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
            init_tracing(&log_filter(LevelFilter::INFO));
            tracing::error!(error = %err, "can't start: fix the configuration");
            return ExitCode::from(EXIT_CONFIG);
        }
    };
    init_tracing(&log_filter(config.log_level));
    // reqwest is built without a crypto provider: aws-lc-rs is the process's.
    meridian_proto::tls::install_provider();
    match block_on(serve(config)).and_then(|served| served) {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) => {
            tracing::error!(error = format!("{err:#}"), "stopped");
            if matches!(err.downcast_ref(), Some(StoreError::Url(_)))
                || matches!(err.downcast_ref(), Some(vault::KeyCheckError::WrongKey))
            {
                ExitCode::from(EXIT_CONFIG)
            } else {
                ExitCode::FAILURE
            }
        }
    }
}

/// The log's filter unless `RUST_LOG` sets one: `level` for Meridian's own
/// targets and at most info for its libraries'.
fn log_filter(level: LevelFilter) -> String {
    let lower = |level: LevelFilter| level.to_string().to_ascii_lowercase();
    format!(
        "{},meridian={}",
        lower(level.min(LevelFilter::INFO)),
        lower(level)
    )
}

/// Opens the store, serves, and closes the store however serving ended.
async fn serve(config: Config) -> anyhow::Result<()> {
    let store = Store::open(&config.database_url).await?;
    let served = serve_with(config, store.clone()).await;
    store.close().await;
    served
}

/// Why serving stopped.
enum Stopped {
    /// SIGINT or SIGTERM.
    Signal,
    /// A background task panicked.
    Panicked,
    /// The HTTP server ended by itself.
    Served(Result<(), tokio::task::JoinError>),
}

/// Runs until SIGINT or SIGTERM, then stops the scheduler, stops accepting,
/// lets requests finish for up to [`DRAIN_TIMEOUT`], and stops the
/// background tasks, newest group first, all within [`SHUTDOWN_TIMEOUT`]. A
/// second signal exits at once. A background task that panics stops it the
/// same way, as an error. While no user exists it says how to get the setup
/// code.
async fn serve_with(config: Config, store: Store) -> anyhow::Result<()> {
    let port = config.port;
    let version = config.version.clone();
    let started = desired::Started::now(store.read()).await?;
    let state = AppState::new(config, store, started).context("start")?;
    if let Some(vault) = &state.vault {
        vault::check_key(&state.store, vault).await?;
    }
    if state.vault.is_none() {
        tracing::warn!(
            "MERIDIAN_SECRETS_KEY is unset: variables, tokens and Cloudflare can't be kept"
        );
    }
    if !state.auth.has_user().await.context("look for a user")? {
        announce_setup(&state);
    }
    github::use_github(
        &state.store,
        state.vault.as_ref(),
        &state.git,
        &state.config,
    )
    .await;

    // Groups stop in the reverse of this order.
    let mut tasks = Tasks::new();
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
        DRAIN_TIMEOUT,
    ));
    tracing::info!(port, version, "Meridian is listening");

    let failed = tasks.failed();
    let stopped = tokio::select! {
        result = &mut served => Stopped::Served(result),
        () = failed.cancelled() => Stopped::Panicked,
        _ = interrupt.recv() => Stopped::Signal,
        _ = terminate.recv() => Stopped::Signal,
    };
    exit_on_second_signal(interrupt, terminate);
    let deadline = Instant::now() + SHUTDOWN_TIMEOUT;
    if let Stopped::Served(result) = stopped {
        tasks.shutdown(deadline).await;
        return match result {
            Ok(()) => Err(anyhow::anyhow!("the server stopped")),
            Err(err) => Err(anyhow::Error::from(err).context("serve")),
        };
    }
    tracing::info!("shutting down");
    // The scheduler stops before requests drain, so no job starts while
    // they finish.
    tasks.cancel("scheduler");
    stop.cancel();
    if let Err(err) = served.await {
        tracing::error!(error = %err, "shut down");
    }
    tasks.shutdown(deadline).await;
    match stopped {
        Stopped::Panicked => Err(anyhow::anyhow!("a background task panicked")),
        Stopped::Signal | Stopped::Served(_) => Ok(()),
    }
}

/// Says how to get the setup code that opens first run. A person at a
/// terminal (`bin/dev`) sees the code itself; a log that others can read,
/// such as the journal, gets only the command that prints it.
fn announce_setup(state: &AppState) {
    if io::stdout().is_terminal() {
        tracing::info!(
            target: ANNOUNCE,
            "Meridian setup code: {}",
            state.auth.setup_code()
        );
    } else {
        tracing::info!(
            target: ANNOUNCE,
            "No account yet: print the setup code with docker exec meridian meridian setup-code"
        );
    }
}

/// Once shutdown has begun, exits at once with [`EXIT_INTERRUPTED`] on the
/// next SIGINT or SIGTERM, for a shutdown that hangs.
fn exit_on_second_signal(mut interrupt: Signal, mut terminate: Signal) {
    tokio::spawn(async move {
        tokio::select! {
            _ = interrupt.recv() => {}
            _ = terminate.recv() => {}
        }
        tracing::warn!("signalled again; exiting now");
        std::process::exit(EXIT_INTERRUPTED);
    });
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
