//! What every Meridian binary does the same way: says its version, logs,
//! writes an error as one line, and stops on a signal.

use std::error::Error;
use std::io::{self, IsTerminal};
use std::sync::OnceLock;

use tokio::signal::unix::{Signal, SignalKind, signal};
use tracing_subscriber::EnvFilter;
use tracing_subscriber::fmt::MakeWriter;

/// The release this is: `MERIDIAN_VERSION` as the process has it, which
/// each image sets, else `dev`. Read at run time, never compiled in, so a
/// release's build reuses the compile its commit already had on main.
pub fn version() -> &'static str {
    static VERSION: OnceLock<String> = OnceLock::new();
    VERSION.get_or_init(|| {
        std::env::var("MERIDIAN_VERSION")
            .ok()
            .map(|version| version.trim().to_owned())
            .filter(|version| !version.is_empty())
            .unwrap_or_else(|| "dev".to_owned())
    })
}

/// How a process that a second signal stopped exits: 128 + SIGINT, as a
/// shell reports an interrupted command.
pub const EXIT_INTERRUPTED: i32 = 130;

/// How a process exits on a setting that a restart can't fix (`EX_CONFIG`):
/// the installer's units don't restart it.
pub const EXIT_CONFIG: u8 = 78;

/// `err` and each of its sources, joined by `: `, for places that need one
/// line: error bodies, log fields, health and the CLI's output. A source
/// whose message the line already ends with (some errors print their source
/// too) is said once.
pub fn report(err: &(dyn Error + 'static)) -> String {
    let mut out = err.to_string();
    let mut source = err.source();
    while let Some(cause) = source {
        let cause_text = cause.to_string();
        if !out.ends_with(&cause_text) {
            out.push_str(": ");
            out.push_str(&cause_text);
        }
        source = cause.source();
    }
    out
}

/// The log target written whatever the level: what a person must see to
/// get in, such as where the setup code is.
pub const ANNOUNCE: &str = "announce";

/// How a process writes its logs.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum LogFormat {
    /// Text in colour, for a person at a terminal.
    Text,
    /// One flat JSON object a line, for journald, `docker logs` and log
    /// shippers.
    Json,
}

impl LogFormat {
    /// Text when `stream` is a terminal, else JSON.
    pub fn of(stream: &impl IsTerminal) -> Self {
        if stream.is_terminal() {
            Self::Text
        } else {
            Self::Json
        }
    }
}

/// Installs the process's logger on stdout, in [`LogFormat::of`] stdout.
/// See [`init_tracing_to`].
pub fn init_tracing(default: &str) {
    init_tracing_to(io::stdout, LogFormat::of(&io::stdout()), default);
}

/// Installs the process's logger, writing to `writer` in `format`. Its
/// filter is `RUST_LOG` when that is set and valid, else `default`
/// (directives such as `info` or `info,meridian=debug`); [`ANNOUNCE`] is
/// written at info either way. Panics are logged through it too. Call it
/// once, first thing.
pub fn init_tracing_to<W>(writer: W, format: LogFormat, default: &str)
where
    W: for<'w> MakeWriter<'w> + Send + Sync + 'static,
{
    let announce = format!("{ANNOUNCE}=info");
    let filter = std::env::var("RUST_LOG")
        .ok()
        .filter(|directives| !directives.trim().is_empty())
        .and_then(|directives| EnvFilter::try_new(format!("{directives},{announce}")).ok())
        .unwrap_or_else(|| EnvFilter::new(format!("{default},{announce}")));
    match format {
        LogFormat::Text => tracing_subscriber::fmt()
            .with_writer(writer)
            .with_ansi(true)
            .with_target(false)
            .with_env_filter(filter)
            .init(),
        LogFormat::Json => tracing_subscriber::fmt()
            .json()
            .flatten_event(true)
            // Events carry their own fields; the module path is noise.
            .with_target(false)
            .with_current_span(false)
            .with_span_list(false)
            .with_writer(writer)
            .with_env_filter(filter)
            .init(),
    }
    std::panic::set_hook(Box::new(|panic| {
        tracing::error!(panic = %panic, "panicked");
    }));
}

/// A future that resolves on the first SIGINT or SIGTERM, for a graceful
/// shutdown. Once it has, a second one exits the process at once with
/// [`EXIT_INTERRUPTED`], so a shutdown that hangs can still be stopped: the
/// handlers replace the signals' default action for the process's life.
/// Call it inside a Tokio runtime; it listens from the call on.
pub fn shutdown_signal() -> io::Result<impl Future<Output = ()> + Send + 'static> {
    let mut interrupt = signal(SignalKind::interrupt())?;
    let mut terminate = signal(SignalKind::terminate())?;
    Ok(async move {
        either(&mut interrupt, &mut terminate).await;
        tracing::info!("shutting down");
        tokio::spawn(async move {
            either(&mut interrupt, &mut terminate).await;
            tracing::warn!("a second signal: exiting now");
            std::process::exit(EXIT_INTERRUPTED);
        });
    })
}

async fn either(interrupt: &mut Signal, terminate: &mut Signal) {
    tokio::select! {
        _ = interrupt.recv() => {}
        _ = terminate.recv() => {}
    }
}
