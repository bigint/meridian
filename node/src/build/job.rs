//! One claimed build, from its source to the finish Meridian records: the
//! checkout and the steps run in a directory of their own, removed after,
//! while the log streams. A build fails in Meridian, not here: what goes
//! wrong ends up in its log and its result.

use std::io;
use std::path::{Path, PathBuf};

use meridian_proto::build::{BuildJob, BuildResult, MAX_ERROR_BYTES};
use tempfile::TempDir;
use tokio_util::sync::CancellationToken;

use super::Config;
use super::api::{Api, ApiError, Finished};
use super::command::{self, StepError};
use super::log::{self, BuildLog};
use super::plan::{self, PlanError};
use super::source::{self, SourceError};
use crate::report::report;

/// Why a build failed, as its log and its result say.
#[derive(Debug, thiserror::Error)]
pub enum JobError {
    #[error("making the build's directory")]
    WorkDir(#[source] io::Error),
    #[error("making the build's directory")]
    WorkDirTask(#[source] tokio::task::JoinError),
    #[error(transparent)]
    Source(#[from] SourceError),
    #[error(transparent)]
    Plan(#[from] PlanError),
    #[error(transparent)]
    Step(#[from] StepError),
    #[error("buildctl wrote no metadata")]
    NoMetadata(#[source] io::Error),
    #[error("buildctl metadata")]
    Metadata(#[source] serde_json::Error),
    #[error("buildctl metadata has no containerimage.digest")]
    NoDigest,
}

/// Builds `job` and tells Meridian how it went. Returns an error only when
/// the finish didn't reach Meridian.
pub(super) async fn run(
    api: &Api,
    config: &Config,
    job: BuildJob,
    shutdown: &CancellationToken,
) -> Result<(), ApiError> {
    let id = job.id;
    tracing::info!(
        "build {id}: {} at {} as {}",
        job.repo,
        job.commit,
        job.image
    );
    // Cancelled when meridian-builder stops, or when Meridian answers a log post with
    // 409 because the build was cancelled or replaced.
    let cancel = shutdown.child_token();
    let cancelled_by_meridian = || cancel.is_cancelled() && !shutdown.is_cancelled();
    let (log, shipper) = log::start(api.clone(), id, cancel.clone());

    let built = build_image(api, config, &job, &log, &cancel).await;
    if let Err(err) = &built
        && !cancelled_by_meridian()
    {
        log.line(format_args!("Build failed: {}", report(err)));
    }
    drop(log);
    if let Err(err) = shipper.await {
        tracing::warn!("build {id}: the log stopped: {err}");
    }

    if cancelled_by_meridian() {
        tracing::info!("build {id}: cancelled");
        return Ok(());
    }
    let result = match built {
        // Say so, or the deployment stays building.
        _ if shutdown.is_cancelled() => {
            BuildResult::failed("meridian-builder stopped before the build finished")
        }
        Ok(digest) => BuildResult::pushed(digest),
        Err(err) => BuildResult::failed(truncate(report(&err), MAX_ERROR_BYTES)),
    };
    if result.error.is_empty() {
        tracing::info!("build {id}: pushed {}@{}", job.image, result.digest);
    } else {
        tracing::warn!("build {id}: failed: {}", result.error);
    }
    // While stopping, the finish still gets every try.
    let stop = if shutdown.is_cancelled() {
        CancellationToken::new()
    } else {
        shutdown.clone()
    };
    if api.finish(id, &result, &stop).await? == Finished::AlreadyStopped {
        tracing::info!("build {id}: cancelled before it finished");
    }
    Ok(())
}

/// Checks out the job's source, runs its steps and returns the pushed
/// image's digest.
async fn build_image(
    api: &Api,
    config: &Config,
    job: &BuildJob,
    log: &BuildLog,
    cancel: &CancellationToken,
) -> Result<String, JobError> {
    let work = work_dir(config.work_dir.clone(), job.id).await?;
    let built = async {
        let dir = work.path();
        log.line(format_args!("Fetching {} at {}", job.repo, job.commit));
        source::fetch(api, job.id, &plan::source_dir(dir), cancel).await?;
        let steps = plan::plan(dir, job).await?;
        tokio::fs::create_dir_all(plan::plan_dir(dir))
            .await
            .map_err(JobError::WorkDir)?;
        for step in &steps {
            log.line(format_args!("$ {step}"));
            command::run(step, dir, &config.buildkit_host, log, cancel).await?;
        }
        read_digest(&plan::metadata_path(dir)).await
    }
    .await;
    remove(work).await;
    built
}

/// A new directory for build `id` in `parent`, or the system's temporary
/// directory.
async fn work_dir(parent: Option<PathBuf>, id: i64) -> Result<TempDir, JobError> {
    tokio::task::spawn_blocking(move || {
        let prefix = format!("meridian-build-{id}-");
        let mut builder = tempfile::Builder::new();
        builder.prefix(&prefix);
        match parent {
            Some(parent) => builder.tempdir_in(parent),
            None => builder.tempdir(),
        }
    })
    .await
    .map_err(JobError::WorkDirTask)?
    .map_err(JobError::WorkDir)
}

/// Removes a build's directory, checkout and all.
async fn remove(work: TempDir) {
    let path = work.path().to_owned();
    match tokio::task::spawn_blocking(move || work.close()).await {
        Ok(Ok(())) => {}
        Ok(Err(err)) => tracing::warn!("removing {}: {err}", path.display()),
        Err(err) => tracing::warn!("removing {}: {err}", path.display()),
    }
}

/// The pushed image's digest, from buildctl's metadata file.
async fn read_digest(path: &Path) -> Result<String, JobError> {
    let raw = tokio::fs::read(path).await.map_err(JobError::NoMetadata)?;
    let metadata: serde_json::Map<String, serde_json::Value> =
        serde_json::from_slice(&raw).map_err(JobError::Metadata)?;
    metadata
        .get("containerimage.digest")
        .and_then(serde_json::Value::as_str)
        .filter(|digest| digest.starts_with("sha256:"))
        .map(str::to_owned)
        .ok_or(JobError::NoDigest)
}

/// `text` cut to at most `limit` bytes, between characters.
fn truncate(mut text: String, limit: usize) -> String {
    let end = text.floor_char_boundary(limit);
    text.truncate(end);
    text
}
