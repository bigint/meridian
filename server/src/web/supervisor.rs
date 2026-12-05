//! Runs the Next.js server, restarts it when it dies, and keeps
//! [`Web::ready`] equal to whether it answers its health probe.
//!
//! Closing Node's stdin is the only way it is stopped: run through `sudo` it
//! belongs to another user, and no signal of ours reaches it. For the same
//! reason a child that stops answering its probe is not restarted; one that
//! exits is.

use std::process::{ExitStatus, Stdio};
use std::sync::Arc;
use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::process::{Child, Command};
use tokio_util::sync::CancellationToken;

use super::Web;
use super::launch::Launch;
use crate::config::Config;

/// How often a child that isn't ready yet is probed.
const PROBE_INTERVAL: Duration = Duration::from_millis(250);
/// How often a ready child is probed again.
const REPROBE_EVERY: Duration = Duration::from_secs(5);
/// Failed probes in a row a ready child is allowed; one more makes it not
/// ready.
const MISSES_ALLOWED: u32 = 2;
const PROBE_TIMEOUT: Duration = Duration::from_secs(2);
/// How long the child has to exit once its stdin closes.
const STOP_TIMEOUT: Duration = Duration::from_secs(10);
const FIRST_BACKOFF: Duration = Duration::from_secs(1);
const MAX_BACKOFF: Duration = Duration::from_secs(30);

#[derive(Debug, thiserror::Error)]
enum SuperviseError {
    #[error("start web server")]
    Start(#[source] std::io::Error),
    #[error("wait for web server")]
    Wait(#[source] std::io::Error),
    #[error("web server exited: {0}")]
    Exited(ExitStatus),
    #[error("web server didn't stop within {STOP_TIMEOUT:?} of closing its stdin")]
    Stop,
}

/// The Next.js server's keeper.
pub struct Supervisor {
    config: Arc<Config>,
    web: Web,
    probe_url: String,
}

impl Supervisor {
    pub fn new(config: &Arc<Config>, web: Web) -> Self {
        Self {
            probe_url: format!("http://{}/healthz", config.web_addr),
            config: Arc::clone(config),
            web,
        }
    }

    /// Runs Next.js until `cancel`, restarting it when it exits: after 1 s,
    /// doubling up to 30 s, back to 1 s after a run that became ready. With
    /// no `MERIDIAN_WEB_DIR` it only probes.
    pub async fn run(self, cancel: CancellationToken) {
        let probe = match Probe::new(self.probe_url.clone()) {
            Ok(probe) => probe,
            Err(err) => {
                tracing::error!(error = report(&err), "web server probe; never ready");
                return;
            }
        };
        let Some(launch) = Launch::for_config(&self.config).await else {
            self.watch(&probe, &cancel).await;
            self.web.set_ready(false);
            return;
        };
        let mut backoff = FIRST_BACKOFF;
        loop {
            let (was_ready, ended) = self.run_once(&launch, &probe, &cancel).await;
            self.web.set_ready(false);
            if cancel.is_cancelled() {
                if let Err(err) = ended {
                    tracing::error!(error = report(&err), "stop web server");
                }
                return;
            }
            if was_ready {
                backoff = FIRST_BACKOFF;
            }
            let reason = ended.err().map_or_default(|err| report(&err));
            tracing::error!(error = reason, retry_in = ?backoff, "web server exited; restarting");
            tokio::select! {
                () = cancel.cancelled() => return,
                () = tokio::time::sleep(backoff) => {}
            }
            backoff = (backoff * 2).min(MAX_BACKOFF);
        }
    }

    /// Runs the child until it exits or `cancel`. Says whether it became
    /// ready, and why it ended: its exit, or a failure to stop it.
    async fn run_once(
        &self,
        launch: &Launch,
        probe: &Probe,
        cancel: &CancellationToken,
    ) -> (bool, Result<(), SuperviseError>) {
        let mut child = match Command::new(&launch.program)
            .args(&launch.args)
            .env_clear()
            .envs(launch.env.iter().map(|(k, v)| (k, v)))
            .current_dir(&launch.dir)
            // Node exits when this pipe closes: when we stop it, or when we
            // die.
            .stdin(Stdio::piped())
            .stdout(Stdio::inherit())
            .stderr(Stdio::inherit())
            .kill_on_drop(true)
            .spawn()
        {
            Ok(child) => child,
            Err(err) => return (false, Err(SuperviseError::Start(err))),
        };
        let stdin = child.stdin.take();

        let monitoring = cancel.child_token();
        let monitor = tokio::spawn(monitor(probe.clone(), self.web.clone(), monitoring.clone()));
        let ended = tokio::select! {
            status = child.wait() => Some(status),
            () = cancel.cancelled() => None,
        };
        monitoring.cancel();
        let became_ready = monitor.await.unwrap_or(false);

        let result = match ended {
            Some(Ok(status)) => Err(SuperviseError::Exited(status)),
            Some(Err(err)) => Err(SuperviseError::Wait(err)),
            None => stop(child, stdin).await,
        };
        (became_ready, result)
    }

    /// Without a child of its own: keeps the ready flag equal to the probe's
    /// answer until `cancel`.
    async fn watch(&self, probe: &Probe, cancel: &CancellationToken) {
        let mut tick = tokio::time::interval(PROBE_INTERVAL);
        loop {
            tokio::select! {
                () = cancel.cancelled() => return,
                _ = tick.tick() => {}
            }
            let answered = tokio::select! {
                () = cancel.cancelled() => return,
                answered = probe.answers() => answered,
            };
            self.web.set_ready(answered);
        }
    }
}

/// Closes the child's stdin and waits for it to exit; past
/// [`STOP_TIMEOUT`], kills it, which works only when it is ours to signal.
async fn stop(
    mut child: Child,
    stdin: Option<tokio::process::ChildStdin>,
) -> Result<(), SuperviseError> {
    drop(stdin);
    if tokio::time::timeout(STOP_TIMEOUT, child.wait())
        .await
        .is_ok()
    {
        return Ok(());
    }
    let _ = child.start_kill();
    let _ = tokio::time::timeout(Duration::from_secs(1), child.wait()).await;
    Err(SuperviseError::Stop)
}

/// Probes until the child answers, then marks it ready; from then on probes
/// every [`REPROBE_EVERY`] until `cancel`: three failures in a row make it
/// not ready, and the next success ready again. Returns whether it became
/// ready.
async fn monitor(probe: Probe, web: Web, cancel: CancellationToken) -> bool {
    // The first tick is at once.
    let mut tick = tokio::time::interval(PROBE_INTERVAL);
    loop {
        tokio::select! {
            () = cancel.cancelled() => return false,
            _ = tick.tick() => {}
        }
        let answered = tokio::select! {
            () = cancel.cancelled() => return false,
            answered = probe.answers() => answered,
        };
        if answered {
            break;
        }
    }
    web.set_ready(true);
    tracing::info!("web server is ready");

    let mut tick =
        tokio::time::interval_at(tokio::time::Instant::now() + REPROBE_EVERY, REPROBE_EVERY);
    let mut misses = 0;
    loop {
        tokio::select! {
            () = cancel.cancelled() => return true,
            _ = tick.tick() => {}
        }
        let answered = tokio::select! {
            () = cancel.cancelled() => return true,
            answered = probe.answers() => answered,
        };
        if answered {
            if misses > MISSES_ALLOWED {
                web.set_ready(true);
                tracing::info!("web server answers its probe again");
            }
            misses = 0;
            continue;
        }
        misses += 1;
        if misses == MISSES_ALLOWED + 1 {
            web.set_ready(false);
            tracing::warn!(failures = misses, "web server stopped answering its probe");
        }
    }
}

/// `GET /healthz` on the Next.js server.
#[derive(Clone)]
struct Probe {
    url: String,
    client: reqwest::Client,
}

impl Probe {
    fn new(url: String) -> Result<Self, reqwest::Error> {
        // Next.js is on this machine: never through a proxy from the
        // environment.
        let client = reqwest::Client::builder()
            .no_proxy()
            .timeout(PROBE_TIMEOUT)
            .build()?;
        Ok(Self { url, client })
    }

    /// Whether it answered 200.
    async fn answers(&self) -> bool {
        match self.client.get(&self.url).send().await {
            Ok(response) => {
                let ok = response.status() == reqwest::StatusCode::OK;
                // Read to the end, so the connection can be reused.
                let _ = response.bytes().await;
                ok
            }
            Err(_) => false,
        }
    }
}
