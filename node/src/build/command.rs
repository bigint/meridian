//! Runs a build's steps (`railpack`, `buildctl`) with their output in the
//! build's log. Each runs in its own process group, so a cancel kills
//! everything it started; and with only the environment it needs, since
//! the steps run code from the repository: meridian-builder's token and
//! anything else in its environment stay out. A step's own environment, the
//! build's secrets, goes on top.

use std::io;
use std::path::Path;
use std::process::{ExitStatus, Stdio};
use std::time::Duration;

use futures_util::StreamExt as _;
use nix::sys::signal::{Signal, killpg};
use nix::unistd::Pid;
use tokio::io::AsyncRead;
use tokio::process::Command;
use tokio::task::JoinHandle;
use tokio_util::io::ReaderStream;
use tokio_util::sync::CancellationToken;

use super::log::BuildLog;
use super::plan::Step;

/// How long a finished or killed step's output may keep coming: a process
/// it left behind can hold the pipes open.
const OUTPUT_GRACE: Duration = Duration::from_secs(5);

/// The variables a step gets from meridian-builder's environment, when set:
/// where programs and the registry credentials are, temporary files,
/// certificates and proxies.
const PASSED_ENV: [&str; 12] = [
    "PATH",
    "HOME",
    "TMPDIR",
    "DOCKER_CONFIG",
    "SSL_CERT_FILE",
    "SSL_CERT_DIR",
    "HTTP_PROXY",
    "HTTPS_PROXY",
    "NO_PROXY",
    "http_proxy",
    "https_proxy",
    "no_proxy",
];
/// And every variable that starts with this: Railpack's own settings.
const PASSED_PREFIX: &str = "RAILPACK_";

/// A step didn't run or didn't succeed.
#[derive(Debug, thiserror::Error)]
pub enum StepError {
    #[error("{0}")]
    Start(String, #[source] io::Error),
    #[error("{0}")]
    Wait(String, #[source] io::Error),
    #[error("{0}: {1}")]
    Failed(String, ExitStatus),
    #[error("cancelled")]
    Cancelled,
}

/// Runs `step` in `dir` against BuildKit at `buildkit_host`, its output
/// going to `log`, until it ends or `cancel` kills it.
pub(super) async fn run(
    step: &Step,
    dir: &Path,
    buildkit_host: &str,
    log: &BuildLog,
    cancel: &CancellationToken,
) -> Result<(), StepError> {
    let passed = std::env::vars_os().filter(|(name, _)| {
        name.to_str()
            .is_some_and(|name| PASSED_ENV.contains(&name) || name.starts_with(PASSED_PREFIX))
    });
    let mut child = Command::new(step.program)
        .args(&step.args)
        .current_dir(dir)
        .env_clear()
        .envs(passed)
        .env("BUILDKIT_HOST", buildkit_host)
        .envs(step.env.iter().map(|(name, value)| (name, value)))
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .process_group(0)
        .kill_on_drop(true)
        .spawn()
        .map_err(|err| StepError::Start(step.name(), err))?;
    let output = [
        child.stdout.take().map(|out| copy(out, log.clone())),
        child.stderr.take().map(|out| copy(out, log.clone())),
    ];

    let status = tokio::select! {
        status = child.wait() => Some(status),
        () = cancel.cancelled() => None,
    };
    if status.is_none() {
        if let Some(pid) = child.id().and_then(|pid| i32::try_from(pid).ok()) {
            // The group may be gone already; the kill below covers the step.
            let _ = killpg(Pid::from_raw(pid), Signal::SIGKILL);
        }
        let _ = child.kill().await;
    }
    for task in output.into_iter().flatten() {
        let abort = task.abort_handle();
        if tokio::time::timeout(OUTPUT_GRACE, task).await.is_err() {
            abort.abort();
        }
    }
    match status {
        None => Err(StepError::Cancelled),
        Some(Err(err)) => Err(StepError::Wait(step.name(), err)),
        Some(Ok(status)) if status.success() => Ok(()),
        Some(Ok(status)) => Err(StepError::Failed(step.name(), status)),
    }
}

/// Copies `out` into `log` as it comes.
fn copy(out: impl AsyncRead + Unpin + Send + 'static, log: BuildLog) -> JoinHandle<()> {
    tokio::spawn(async move {
        let mut chunks = ReaderStream::new(out);
        while let Some(Ok(chunk)) = chunks.next().await {
            log.write(chunk);
        }
    })
}
