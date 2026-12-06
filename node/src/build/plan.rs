//! How a checkout is built: BuildKit's Dockerfile frontend with the
//! service's Dockerfile path, or its root directory's `Dockerfile`, else a
//! Railpack plan with the service's own build and start commands. The root
//! directory is the build's context either way, and either way the build
//! sees the job's variables, as Railway's do: Railpack's steps get every one
//! in their environment, and a Dockerfile gets those it declares with `ARG`,
//! and any as a secret, `RUN --mount=type=secret,id=NAME`. BuildKit exports
//! the image as an OCI layout into the build's directory, for
//! meridian-builder to push: BuildKit's network can't reach the registry.

use std::ffi::{OsStr, OsString};
use std::fmt;
use std::io;
use std::path::{Path, PathBuf};

use meridian_proto::build::{BuildJob, PER_DEPLOYMENT_ARGS};
use sha2::{Digest as _, Sha256};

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

/// One program a build runs. Its arguments and environment hold the job's
/// variables, which may be secrets: it has no `Debug`, and its `Display`
/// leaves their values out.
pub(super) struct Step {
    pub program: &'static str,
    pub args: Vec<OsString>,
    /// Set on top of what [`super::command`] passes from meridian-builder's
    /// own environment: where `buildctl` reads the secrets from.
    pub env: Vec<(String, String)>,
}

impl Step {
    fn new(program: &'static str) -> Self {
        Self {
            program,
            args: Vec::new(),
            env: Vec::new(),
        }
    }

    fn arg(mut self, arg: impl AsRef<OsStr>) -> Self {
        self.args.push(arg.as_ref().to_owned());
        self
    }

    /// Every one of `job`'s variables as a BuildKit secret, its id the
    /// variable's name, its value in this step's environment under a name
    /// of its own, so that no variable can replace one `buildctl` itself
    /// reads, such as `PATH`.
    fn secrets(mut self, job: &BuildJob) -> Self {
        for (name, value) in &job.build_args {
            let env = format!("{SECRET_ENV}{name}");
            self = self.arg("--secret").arg(format!("id={name},env={env}"));
            self.env.push((env, value.clone()));
        }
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

/// The command as the build log shows it: a variable's value may be a
/// secret, so only its name shows, in a build argument and in Railpack's
/// `--env`.
impl fmt::Display for Step {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.program)?;
        let mut after_env = false;
        for arg in &self.args {
            let arg = arg.to_string_lossy();
            let secret = if after_env {
                arg.split_once('=').map(|(name, _)| ("", name))
            } else {
                arg.strip_prefix(BUILD_ARG)
                    .and_then(|a| a.split_once('='))
                    .map(|(name, _)| (BUILD_ARG, name))
            };
            match secret {
                Some((prefix, name)) => write!(f, " {prefix}{name}=…")?,
                None => write!(f, " {arg}")?,
            }
            after_env = arg == RAILPACK_ENV;
        }
        Ok(())
    }
}

/// How BuildKit's frontends take a build argument:
/// `--opt build-arg:NAME=value`.
const BUILD_ARG: &str = "build-arg:";
/// How `railpack prepare` takes a variable: `--env NAME=value`.
const RAILPACK_ENV: &str = "--env";
/// The prefix of the environment variables `buildctl` reads the secrets
/// from.
const SECRET_ENV: &str = "MERIDIAN_SECRET_";

/// The steps that build `job` from the checkout in `work` and export it to
/// [`image_dir`].
pub(super) async fn plan(work: &Path, job: &BuildJob) -> Result<Vec<Step>, PlanError> {
    let root = root_dir(&source_dir(work), job.root_dir.as_deref()).await?;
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

    if let Some(file) = dockerfile(&root, job.dockerfile_path.as_deref()).await? {
        let (Some(dir), Some(name)) = (file.parent(), file.file_name()) else {
            return Err(PlanError::Dockerfile(file.display().to_string()));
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
        return Ok(vec![export(step.secrets(job))]);
    }

    let plan = plan_dir(work);
    let mut prepare = Step::new("railpack")
        .arg("prepare")
        .arg(&root)
        .arg("--plan-out")
        .arg(plan.join("railpack-plan.json"));
    if let Some(command) = &job.build_command {
        prepare = prepare.arg("--build-cmd").arg(command);
    }
    if let Some(command) = &job.start_command {
        prepare = prepare.arg("--start-cmd").arg(command);
    }
    // Railpack reads its own settings, `RAILPACK_*`, from these too, and
    // lists every one in the plan as a secret its steps mount.
    for (key, value) in &job.build_args {
        prepare = prepare.arg(RAILPACK_ENV).arg(format!("{key}={value}"));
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
                .arg("filename=railpack-plan.json")
                .arg("--opt")
                .arg(format!("{BUILD_ARG}secrets-hash={}", secrets_hash(job)))
                .secrets(job),
        ),
    ])
}

/// What Railpack's frontend keys the cache of a step that mounts secrets
/// on, so that a step reruns once a variable changes: the variables'
/// names and values, hashed. Meridian's [`PER_DEPLOYMENT_ARGS`] are left
/// out, or every build would miss the cache of every such step, even a
/// redeploy of the same commit.
fn secrets_hash(job: &BuildJob) -> String {
    let mut hash = Sha256::new();
    let cached = job
        .build_args
        .iter()
        .filter(|(name, _)| !PER_DEPLOYMENT_ARGS.contains(&name.as_str()));
    for (name, value) in cached {
        // A name has no `=` and neither has a NUL, which no environment
        // variable can hold: no two sets of variables hash alike.
        hash.update(format!("{name}={value}\0"));
    }
    hex::encode(hash.finalize())
}

/// The Dockerfile to build with: `relative` inside `root` when it is set,
/// a file reached without leaving `root`, even through a symlink; else
/// `root`'s own `Dockerfile` when it has one, and `None` for Railpack.
async fn dockerfile(root: &Path, relative: Option<&str>) -> Result<Option<PathBuf>, PlanError> {
    let Some(relative) = relative.filter(|r| !r.trim_matches('/').is_empty()) else {
        let file = root.join("Dockerfile");
        let found = tokio::fs::metadata(&file)
            .await
            .is_ok_and(|meta| meta.is_file());
        return Ok(found.then_some(file));
    };
    let trimmed = relative.trim_matches('/');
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
async fn root_dir(src: &Path, relative: Option<&str>) -> Result<PathBuf, PlanError> {
    let Some(relative) = relative.filter(|r| !r.trim_matches('/').is_empty()) else {
        return Ok(src.to_owned());
    };
    let missing = || PlanError::RootDir(relative.to_owned());
    let trimmed = relative.trim_matches('/');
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
