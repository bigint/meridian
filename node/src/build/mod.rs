//! `meridian-builder` builds Meridian's deployments on a builder: every interval
//! it claims the oldest queued build, fetches the commit's source through
//! Meridian, builds it with its Dockerfile or Railpack on BuildKit, pushes
//! the image to the builder's registry, streams the log as it goes and says
//! how the build ended. A 409 or 404 on the log means the build was
//! cancelled, or is no longer this builder's.
//!
//! Which build runs is Meridian's call: it skips a `[skip ci]` commit and
//! replaces a queued build with a newer commit's before a builder claims it.

mod api;
mod command;
mod job;
mod log;
mod path;
mod plan;
mod source;

use std::path::PathBuf;
use std::time::Duration;

use meridian_proto::runtime::report;
use tokio_util::sync::CancellationToken;

pub use self::api::ApiError;
pub use self::command::StepError;
pub use self::job::JobError;
pub use self::plan::PlanError;
pub use self::source::SourceError;
use crate::env_or;
use crate::meridian::{self, Meridian, MeridianError};

/// buildkitd as the installer runs it: its unix socket, in the volume the
/// installer shares between `meridian-buildkitd` and `meridian-builder`.
pub const DEFAULT_BUILDKIT_HOST: &str = "unix:///run/buildkit/buildkitd.sock";

/// The User-Agent of a builder's requests.
pub fn user_agent() -> String {
    format!("meridian-builder/{}", crate::VERSION)
}

/// What `meridian-builder` needs, from its flag and the environment.
#[derive(Debug, Clone)]
pub struct Config {
    pub meridian: meridian::Config,
    /// `--interval`: how often to ask Meridian for a build.
    pub interval: Duration,
    /// `BUILDKIT_HOST`, passed on to `buildctl`.
    pub buildkit_host: String,
    /// `MERIDIAN_BUILD_DIR`: where builds unpack; none for the system's
    /// temporary directory.
    pub work_dir: Option<PathBuf>,
}

impl Config {
    pub fn from_env(interval: Duration) -> Result<Self, meridian::ConfigError> {
        Ok(Self {
            meridian: meridian::Config::from_env()?,
            interval,
            buildkit_host: env_or("BUILDKIT_HOST", DEFAULT_BUILDKIT_HOST),
            work_dir: std::env::var_os("MERIDIAN_BUILD_DIR")
                .filter(|dir| !dir.is_empty())
                .map(PathBuf::from),
        })
    }
}

/// Why `meridian-builder` stopped.
#[derive(Debug, thiserror::Error)]
pub enum BuildError {
    #[error("setting up the Meridian client")]
    Meridian(#[from] MeridianError),
}

/// Runs `meridian-builder` until `shutdown`, one build at a time. Returns an
/// error only for what retrying can't fix.
pub async fn run(config: Config, shutdown: CancellationToken) -> Result<(), BuildError> {
    // No overall timeout: each request sets its own, as a source download
    // may take minutes.
    let api = api::Api::new(Meridian::new(&config.meridian, &user_agent(), None)?);
    loop {
        let claimed = tokio::select! {
            claimed = api.claim() => claimed,
            () = shutdown.cancelled() => return Ok(()),
        };
        match claimed {
            Ok(Some(job)) => {
                let id = job.id;
                if let Err(err) = job::run(&api, &config, job, &shutdown).await {
                    tracing::warn!("build {id}: {}", report(&err));
                }
                if shutdown.is_cancelled() {
                    return Ok(());
                }
                // There may be more queued: ask again at once.
                continue;
            }
            Ok(None) => {}
            Err(err) => tracing::warn!("{}", report(&err)),
        }
        tokio::select! {
            () = tokio::time::sleep(config.interval) => {}
            () = shutdown.cancelled() => return Ok(()),
        }
    }
}
