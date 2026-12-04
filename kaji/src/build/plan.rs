//! How a checkout is built: BuildKit's Dockerfile frontend when the
//! service's root directory has a `Dockerfile`, else a Railpack plan with
//! the service's own build and start commands. Either way the image is
//! pushed to the builder's registry and its digest left in a metadata file.

use std::ffi::{OsStr, OsString};
use std::fmt;
use std::io;
use std::path::{Path, PathBuf};

use meridian_proto::build::BuildJob;

use super::path::inside;

/// The BuildKit frontend that builds a Railpack plan. Its version matches
/// the `railpack` binary in Kaji's image.
pub(super) const RAILPACK_FRONTEND: &str = "ghcr.io/railwayapp/railpack-frontend:v0.45.0";

/// A build's directory holds the checkout in `src`, the Railpack plan in
/// `plan` and BuildKit's metadata in `metadata.json`.
pub(super) fn source_dir(work: &Path) -> PathBuf {
    work.join("src")
}

pub(super) fn plan_dir(work: &Path) -> PathBuf {
    work.join("plan")
}

pub(super) fn metadata_path(work: &Path) -> PathBuf {
    work.join("metadata.json")
}

/// The service's root directory isn't a directory of the repository.
#[derive(Debug, thiserror::Error)]
pub enum PlanError {
    #[error("root directory {0:?} isn't in the repository")]
    RootDir(String),
    #[error("reading the checkout")]
    Checkout(#[source] io::Error),
}

/// One program a build runs.
#[derive(Debug, Clone)]
pub(super) struct Step {
    pub program: &'static str,
    pub args: Vec<OsString>,
}

impl Step {
    fn new(program: &'static str) -> Self {
        Self {
            program,
            args: Vec::new(),
        }
    }

    fn arg(mut self, arg: impl AsRef<OsStr>) -> Self {
        self.args.push(arg.as_ref().to_owned());
        self
    }

    /// The program and its first argument, which say which step failed.
    pub(super) fn name(&self) -> String {
        match self.args.first() {
            Some(first) => format!("{} {}", self.program, first.to_string_lossy()),
            None => self.program.to_owned(),
        }
    }
}

impl fmt::Display for Step {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.program)?;
        for arg in &self.args {
            write!(f, " {}", arg.to_string_lossy())?;
        }
        Ok(())
    }
}

/// The steps that build `job` from the checkout in `work` and push it as
/// `job.image`.
pub(super) async fn plan(work: &Path, job: &BuildJob) -> Result<Vec<Step>, PlanError> {
    let root = root_dir(&source_dir(work), &job.root_dir).await?;
    let push = |step: Step| {
        step.arg("--output")
            .arg(format!(
                "type=image,name={},push=true,registry.insecure=true",
                job.image
            ))
            .arg("--metadata-file")
            .arg(metadata_path(work))
    };
    let local = |name: &str, dir: &Path| {
        let mut arg = OsString::from(format!("{name}="));
        arg.push(dir);
        arg
    };

    let dockerfile = tokio::fs::metadata(root.join("Dockerfile")).await;
    if dockerfile.is_ok_and(|meta| meta.is_file()) {
        return Ok(vec![push(
            Step::new("buildctl")
                .arg("build")
                .arg("--frontend")
                .arg("dockerfile.v0")
                .arg("--local")
                .arg(local("context", &root))
                .arg("--local")
                .arg(local("dockerfile", &root)),
        )]);
    }

    let plan = plan_dir(work);
    let mut prepare = Step::new("railpack")
        .arg("prepare")
        .arg(&root)
        .arg("--plan-out")
        .arg(plan.join("railpack-plan.json"));
    if !job.build_command.is_empty() {
        prepare = prepare.arg("--build-cmd").arg(&job.build_command);
    }
    if !job.start_command.is_empty() {
        prepare = prepare.arg("--start-cmd").arg(&job.start_command);
    }
    Ok(vec![
        prepare,
        push(
            Step::new("buildctl")
                .arg("build")
                .arg("--frontend")
                .arg("gateway.v0")
                .arg("--opt")
                .arg(format!("source={RAILPACK_FRONTEND}"))
                .arg("--local")
                .arg(local("context", &root))
                .arg("--local")
                .arg(local("dockerfile", &plan))
                .arg("--opt")
                .arg("filename=railpack-plan.json"),
        ),
    ])
}

/// The service's root directory inside the checkout `src`: a directory that
/// exists there, reached without leaving `src`, even through a symlink.
async fn root_dir(src: &Path, relative: &str) -> Result<PathBuf, PlanError> {
    let missing = || PlanError::RootDir(relative.to_owned());
    let trimmed = relative.trim_matches('/');
    if trimmed.is_empty() {
        return Ok(src.to_owned());
    }
    let clean = inside(Path::new(""), Path::new(trimmed)).ok_or_else(missing)?;
    let root = src.join(clean);
    let real = tokio::fs::canonicalize(&root)
        .await
        .map_err(|_| missing())?;
    let base = tokio::fs::canonicalize(src)
        .await
        .map_err(PlanError::Checkout)?;
    if !real.starts_with(&base) {
        return Err(missing());
    }
    match tokio::fs::metadata(&real).await {
        Ok(meta) if meta.is_dir() => Ok(root),
        _ => Err(missing()),
    }
}
