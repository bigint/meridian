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

const INTERVAL: Duration = Duration::from_secs(3);

pub const DEFAULT_BUILDKIT_HOST: &str = "unix:///run/buildkit/buildkitd.sock";

pub fn user_agent() -> String {
    format!("meridian-builder/{}", crate::version())
}

#[derive(Debug)]
pub struct Config {
    pub meridian: meridian::Config,
    pub buildkit_host: String,
    pub registry: String,
    /// A push holds this lock shared, so the registry's garbage collector never runs during one.
    pub registry_lock: PathBuf,
}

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

#[derive(Debug, thiserror::Error)]
pub enum BuildError {
    #[error("setting up the Meridian client")]
    Meridian(#[from] MeridianError),
    #[error("MERIDIAN_REGISTRY")]
    Registry(#[from] RegistryError),
}

pub async fn run(config: Config, shutdown: CancellationToken) -> Result<(), BuildError> {
    // No overall timeout: a source download may take minutes.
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
