use std::io::{self, IsTerminal as _};
use std::net::{Ipv4Addr, Ipv6Addr};
use std::process::ExitCode;
use std::time::Duration;

use anyhow::Context as _;
use meridian_proto::runtime::{ANNOUNCE, EXIT_CONFIG, EXIT_INTERRUPTED, init_tracing};
use tokio::net::TcpListener;
use tokio::signal::unix::{Signal, SignalKind, signal};
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;

use crate::api::{self, AppState};
use crate::config::Config;
use crate::store::{Store, StoreError};
use crate::tasks::Tasks;
use crate::world::Worlds;
use crate::{
    block_on, clickhouse, desired, github, ingest, leader, listen, live, liveness, vault, world,
};

const DRAIN_TIMEOUT: Duration = Duration::from_secs(10);
// Fits within the 30 seconds the container gets to stop.
const SHUTDOWN_TIMEOUT: Duration = Duration::from_secs(25);

pub(crate) fn serve_command() -> ExitCode {
    let config = match Config::from_env() {
        Ok(config) => config,
        Err(err) => {
            init_tracing("info");
            tracing::error!(error = %err, "can't start: fix the configuration");
            return ExitCode::from(EXIT_CONFIG);
        }
    };
    init_tracing("info");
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

async fn serve(config: Config) -> anyhow::Result<()> {
    let store = Store::open(&config.database_url).await?;
    let served = serve_with(config, store.clone()).await;
    store.close().await;
    served
}

enum Stopped {
    Signal,
    Panicked,
    Served(Result<(), tokio::task::JoinError>),
}

async fn serve_with(config: Config, store: Store) -> anyhow::Result<()> {
    let port = config.port;
    let version = config.version.clone();
    let started = desired::Started::now(store.read()).await?;
    let changes = world::listen(&store).await.context("listen for changes")?;
    let worlds = Worlds::load(&store).await.context("load desired state")?;
    let state = AppState::new(config, store, started, worlds).context("start")?;
    vault::check_key(&state.store, &state.vault).await?;
    if !state.auth.has_user().await.context("look for a user")? {
        announce_setup(&state);
    }
    github::use_app(&state.store, &state.vault, &state.git).await;

    // Groups stop in the reverse of this order.
    let mut tasks = Tasks::new();
    // First, so it stops last and writes back what the others heard.
    liveness::spawn(&state, &mut tasks);
    world::spawn(&state, changes, &mut tasks);
    live::spawn(&state, &mut tasks);
    github::app::spawn(&state, &mut tasks);
    ingest::spawn(&state, &mut tasks);
    clickhouse::spawn(&state, &mut tasks);
    // Last, so it stops first and no job starts while requests drain.
    leader::spawn(&state, &mut tasks);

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
    // Stop the background work first so no job starts while requests drain.
    tasks.cancel("leader");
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

// A terminal sees the code; a shared log gets only the command that prints it.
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

async fn listen(port: u16) -> io::Result<TcpListener> {
    match TcpListener::bind((Ipv6Addr::UNSPECIFIED, port)).await {
        Ok(listener) => Ok(listener),
        Err(_) => TcpListener::bind((Ipv4Addr::UNSPECIFIED, port)).await,
    }
}
