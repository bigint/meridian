//! How a checkout is built: BuildKit's Dockerfile frontend with the
//! service's Dockerfile path, or its root directory's `Dockerfile`, else a
//! Railpack plan with the service's own build and start commands. The root
//! directory is the build's context either way, and a Dockerfile build gets
//! the job's build arguments. BuildKit exports the image as an OCI layout
//! into the build's directory, for meridian-builder to push: BuildKit's
//! network can't reach the registry.

use std::ffi::{OsStr, OsString};
use std::fmt;
use std::io;
use std::path::{Path, PathBuf};

use meridian_proto::build::BuildJob;

use super::path::inside;

/// The BuildKit frontend that builds a Railpack plan, by digest: it runs in
/// privileged buildkitd. Its version matches the `railpack` binary in
/// meridian-builder's image.
pub(super) const RAILPACK_FRONTEND: &str = "ghcr.io/railwayapp/railpack-frontend:v0.45.0@sha256:3620d603951c274718afae19c23b6fb86cfa1b2a48b0b5e107b8c8e8d6a2ef01";

/// A build's directory holds the checkout in `src`, the Railpack plan in
/// `plan` and the built image, an OCI layout, in `image`.
pub(super) fn source_dir(work: &Path) -> PathBuf {
    work.join("src")
}

pub(super) fn plan_dir(work: &Path) -> PathBuf {
    work.join("plan")
}

pub(super) fn image_dir(work: &Path) -> PathBuf {
    work.join("image")
}

/// The service's root directory isn't a directory of the repository, or
/// its Dockerfile path isn't a file in it.
#[derive(Debug, thiserror::Error)]
pub enum PlanError {
    #[error("root directory {0:?} isn't in the repository")]
    RootDir(String),
    #[error("Dockerfile {0:?} isn't a file in the root directory")]
    Dockerfile(String),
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

/// The command as the build log shows it: a build argument's value may be
/// a secret, so only its name shows.
impl fmt::Display for Step {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.program)?;
        for arg in &self.args {
            let arg = arg.to_string_lossy();
            match arg.strip_prefix(BUILD_ARG).and_then(|a| a.split_once('=')) {
                Some((name, _)) => write!(f, " {BUILD_ARG}{name}=…")?,
                None => write!(f, " {arg}")?,
            }
        }
        Ok(())
    }
}

/// How BuildKit's Dockerfile frontend takes a build argument:
/// `--opt build-arg:NAME=value`.
const BUILD_ARG: &str = "build-arg:";

/// The steps that build `job` from the checkout in `work` and export it to
/// [`image_dir`].
pub(super) async fn plan(work: &Path, job: &BuildJob) -> Result<Vec<Step>, PlanError> {
    let root = root_dir(&source_dir(work), &job.root_dir).await?;
    // An unpacked layout, written by buildctl here on the builder's side.
    let export = |step: Step| {
        let mut output = OsString::from("type=oci,tar=false,dest=");
        output.push(image_dir(work));
        step.arg("--output").arg(output)
    };
    let local = |name: &str, dir: &Path| {
        let mut arg = OsString::from(format!("{name}="));
        arg.push(dir);
        arg
    };

    if let Some(file) = dockerfile(&root, &job.dockerfile_path).await? {
        let (Some(dir), Some(name)) = (file.parent(), file.file_name()) else {
            return Err(PlanError::Dockerfile(job.dockerfile_path.clone()));
        };
        let mut step = Step::new("buildctl")
            .arg("build")
            .arg("--frontend")
            .arg("dockerfile.v0")
            .arg("--local")
            .arg(local("context", &root))
            .arg("--local")
            .arg(local("dockerfile", dir))
            .arg("--opt")
            .arg({
                let mut opt = OsString::from("filename=");
                opt.push(name);
                opt
            });
        for (key, value) in &job.build_args {
            step = step.arg("--opt").arg(format!("{BUILD_ARG}{key}={value}"));
        }
        return Ok(vec![export(step)]);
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
        export(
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

/// The Dockerfile to build with: `relative` inside `root` when it is set,
/// a file reached without leaving `root`, even through a symlink; else
/// `root`'s own `Dockerfile` when it has one, and `None` for Railpack.
async fn dockerfile(root: &Path, relative: &str) -> Result<Option<PathBuf>, PlanError> {
    let trimmed = relative.trim_matches('/');
    if trimmed.is_empty() {
        let file = root.join("Dockerfile");
        let found = tokio::fs::metadata(&file)
            .await
            .is_ok_and(|meta| meta.is_file());
        return Ok(found.then_some(file));
    }
    let missing = || PlanError::Dockerfile(relative.to_owned());
    let clean = inside(Path::new(""), Path::new(trimmed)).ok_or_else(missing)?;
    let file = root.join(clean);
    let real = tokio::fs::canonicalize(&file)
        .await
        .map_err(|_| missing())?;
    let base = tokio::fs::canonicalize(root)
        .await
        .map_err(PlanError::Checkout)?;
    if !real.starts_with(&base) {
        return Err(missing());
    }
    match tokio::fs::metadata(&real).await {
        Ok(meta) if meta.is_file() => Ok(Some(file)),
        _ => Err(missing()),
    }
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
