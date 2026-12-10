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

use std::collections::BTreeSet;
use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;

use meridian_proto::runtime::report;
use tokio::task::{JoinError, JoinSet};
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;
use uuid::Uuid;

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
    let config = Arc::new(config);
    // Meridian decides how many run at once: it hands out a build only while there is room.
    let mut builds: JoinSet<Uuid> = JoinSet::new();
    let mut running: BTreeSet<Uuid> = BTreeSet::new();
    let mut prune_at = Instant::now() + prune::PRUNE_FIRST;
    loop {
        while let Some(done) = builds.try_join_next() {
            ended(&mut running, done);
        }
        let ids: Vec<Uuid> = running.iter().copied().collect();
        let claimed = tokio::select! {
            claimed = api.claim(&ids) => claimed,
            () = shutdown.cancelled() => break,
        };
        match claimed {
            Ok(Some(job)) => {
                let id = job.id;
                running.insert(id);
                let (api, config, shutdown) = (api.clone(), Arc::clone(&config), shutdown.clone());
                builds.spawn(async move {
                    if let Err(err) = job::run(&api, &config, job, &shutdown).await {
                        tracing::warn!("build {id}: {}", report(&err));
                    }
                    id
                });
                // There may be more queued, and room for them: ask again at once.
                continue;
            }
            // The registry is cleaned only with no build in flight.
            Ok(None) if running.is_empty() && Instant::now() >= prune_at => {
                tokio::select! {
                    pruned = prune::prune(&api, &registry) => if let Err(err) = pruned {
                        tracing::warn!("registry cleanup: {}", report(&err));
                    },
                    () = shutdown.cancelled() => break,
                }
                prune_at = Instant::now() + prune::PRUNE_EVERY;
            }
            Ok(None) => {}
            Err(err) => tracing::warn!("{}", report(&err)),
        }
        tokio::select! {
            () = tokio::time::sleep(INTERVAL) => {}
            // A build that ended frees room: ask again at once.
            Some(done) = builds.join_next() => ended(&mut running, done),
            () = shutdown.cancelled() => break,
        }
    }
    // Each build stops on `shutdown` itself.
    while builds.join_next().await.is_some() {}
    Ok(())
}

fn ended(running: &mut BTreeSet<Uuid>, done: Result<Uuid, JoinError>) {
    match done {
        Ok(id) => {
            running.remove(&id);
        }
        Err(err) => tracing::warn!("a build's task ended: {err}"),
    }
}
