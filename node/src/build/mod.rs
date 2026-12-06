//! `meridian-builder` builds Meridian's deployments on a builder: every
//! [`INTERVAL`] it claims the oldest queued build, fetches the commit's source through
//! Meridian, builds it with its Dockerfile or Railpack on BuildKit, pushes
//! the image BuildKit exported to the builder's registry itself, streams the
//! log as it goes and says how the build ended. A 409 or 404 on the log
//! means the build was cancelled, or is no longer this builder's.
//!
//! While no build is queued it cleans its registry up every
//! [`prune::PRUNE_EVERY`], deleting the images Meridian lets go of.
//!
//! Which build runs is Meridian's call: it skips a `[skip ci]` commit and
//! replaces a queued build with a newer commit's before a builder claims it.

mod api;
mod command;
mod job;
mod log;
mod path;
mod plan;
mod prune;
mod push;
mod registry;
mod source;

use std::path::PathBuf;
use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;

use self::registry::RegistryError;
use crate::env_or;
use crate::meridian::{self, Meridian, MeridianError};

/// How often to ask Meridian for a build.
const INTERVAL: Duration = Duration::from_secs(3);

/// buildkitd as the installer runs it: its unix socket, in the volume the
/// installer shares between `meridian-buildkitd` and `meridian-builder`.
pub const DEFAULT_BUILDKIT_HOST: &str = "unix:///run/buildkit/buildkitd.sock";

/// The User-Agent of a builder's requests.
pub fn user_agent() -> String {
    format!("meridian-builder/{}", crate::version())
}

/// What `meridian-builder` needs, from the environment.
#[derive(Debug)]
pub struct Config {
    pub meridian: meridian::Config,
    /// `BUILDKIT_HOST`, passed on to `buildctl`.
    pub buildkit_host: String,
    /// `MERIDIAN_REGISTRY`: the builder's registry on its loopback,
    /// `host:port`, which builds push to and which is cleaned up between
    /// builds.
    pub registry: String,
    /// `MERIDIAN_REGISTRY_LOCK`: the file whose lock a push holds, shared,
    /// so the registry's garbage collector never runs during one.
    pub registry_lock: PathBuf,
}

/// A missing or malformed `meridian-builder` setting.
#[derive(Debug, thiserror::Error)]
pub enum ConfigError {
    #[error(transparent)]
    Meridian(#[from] meridian::ConfigError),
    #[error("{0} is required")]
    Required(&'static str),
}

impl Config {
    pub fn from_env() -> Result<Self, ConfigError> {
        let required = |name| {
            std::env::var(name)
                .ok()
                .filter(|value| !value.is_empty())
                .ok_or(ConfigError::Required(name))
        };
        Ok(Self {
            meridian: meridian::Config::from_env()?,
            buildkit_host: env_or("BUILDKIT_HOST", DEFAULT_BUILDKIT_HOST),
            registry: required("MERIDIAN_REGISTRY")?,
            registry_lock: required("MERIDIAN_REGISTRY_LOCK")?.into(),
        })
    }
}

/// Why `meridian-builder` stopped.
#[derive(Debug, thiserror::Error)]
pub enum BuildError {
    #[error("setting up the Meridian client")]
    Meridian(#[from] MeridianError),
    #[error("MERIDIAN_REGISTRY")]
    Registry(#[from] RegistryError),
}

/// Runs `meridian-builder` until `shutdown`, one build at a time. Returns an
/// error only for what retrying can't fix.
pub async fn run(config: Config, shutdown: CancellationToken) -> Result<(), BuildError> {
    // No overall timeout: each request sets its own, as a source download
    // may take minutes.
    let api = api::Api::new(Meridian::new(&config.meridian, &user_agent(), None)?);
    let registry = registry::Registry::new(&config.registry, &user_agent())?;
    let mut prune_at = Instant::now() + prune::PRUNE_FIRST;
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
            Ok(None) => {
                if Instant::now() >= prune_at {
                    tokio::select! {
                        pruned = prune::prune(&api, &registry) => if let Err(err) = pruned {
                            tracing::warn!("registry cleanup: {}", report(&err));
                        },
                        () = shutdown.cancelled() => return Ok(()),
                    }
                    prune_at = Instant::now() + prune::PRUNE_EVERY;
                }
            }
            Err(err) => tracing::warn!("{}", report(&err)),
        }
        tokio::select! {
            () = tokio::time::sleep(INTERVAL) => {}
            () = shutdown.cancelled() => return Ok(()),
        }
    }
}
