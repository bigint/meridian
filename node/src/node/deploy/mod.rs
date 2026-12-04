//! Deploying a unit, and taking one off the host.
//!
//! A deploy starts the new container beside the old one. A unit with
//! domains then has the proxy health-check the new container and switch its
//! traffic over; one without waits for its container to settle, and the
//! proxy stops routing it, in case it had domains before. Only then are the
//! old containers stopped, so a failed deploy leaves the old version serving
//! and discards the new container. Stopped containers stay for a rollback,
//! the newest few of them; an older one's image goes with it once nothing
//! uses it.

mod plan;
mod remove;
mod spec;

use std::time::Duration;

use meridian_proto::node::Unit;
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio_util::sync::CancellationToken;

pub use self::remove::remove;
pub use self::spec::Target;
use super::docker::{DockerError, Engine, Health, State, Summary, short};
use super::proxy::{NETWORK, Proxy, ProxyError, STOP_TIMEOUT, SwitchError};

/// How long a container without domains must stay up after starting.
const SETTLE: Duration = Duration::from_secs(5);
/// How long such a container's own health check has to pass.
const HEALTH_TIMEOUT: Duration = Duration::from_secs(30);
const HEALTH_INTERVAL: Duration = Duration::from_secs(1);
/// How long removing a failed new container may take: it runs even once
/// the deploy was interrupted.
const DISCARD_TIMEOUT: Duration = Duration::from_secs(60);

/// Why a deploy failed.
#[derive(Debug, thiserror::Error)]
pub enum DeployError {
    #[error(transparent)]
    Docker(#[from] DockerError),
    #[error(transparent)]
    Proxy(#[from] ProxyError),
    #[error("{name}: container {} after start", state.as_str())]
    Exited { name: String, state: State },
    #[error("{name}: container gone after start")]
    Gone { name: String },
    #[error("{name}: container is unhealthy")]
    Unhealthy { name: String },
    #[error("{name}: container not healthy after {}s ({})", HEALTH_TIMEOUT.as_secs(), health.as_str())]
    NotHealthy { name: String, health: Health },
    #[error("{name}: interrupted")]
    Cancelled { name: String },
    #[error(transparent)]
    Switch(#[from] SwitchError),
    /// The proxy may route to the new container: it stays.
    #[error(
        "{switch}; outcome unknown (asking the proxy: {list}); kept new container {name} at {target}; run 'docker exec meridian-proxy meridian-proxy list' on the host to see which target is serving"
    )]
    OutcomeUnknown {
        switch: String,
        list: String,
        name: String,
        target: String,
    },
    /// The proxy routes to the new container: it stays.
    #[error(
        "deploy interrupted after the proxy switched {service} to {target}; the new version is serving, old versions were not stopped; rerun to finish"
    )]
    SwitchedNotFinished { service: String, target: String },
}

impl DeployError {
    /// Whether the proxy routes, or may route, to the new container, which
    /// must then stay.
    fn is_live(&self) -> bool {
        matches!(
            self,
            Self::OutcomeUnknown { .. } | Self::SwitchedNotFinished { .. }
        )
    }
}

/// Deploys units on this host.
#[derive(Debug, Clone, Copy)]
pub struct Deployer<'a> {
    pub engine: &'a Engine,
    pub proxy: Proxy<'a>,
    pub shutdown: &'a CancellationToken,
}

impl Deployer<'_> {
    /// Brings `unit` up: the proxy first, the image, then the new container
    /// beside the old ones, the switch, and the old ones stopped.
    pub async fn deploy(&self, unit: &Unit) -> Result<(), DeployError> {
        let target = Target::new(unit);
        let engine = self.engine;
        engine.ensure_network(NETWORK, None).await?;
        self.proxy.ensure(self.shutdown).await?;

        engine.pull(&target.reference, self.shutdown).await?;
        tracing::info!(unit = %unit.key, "pulled {}", target.reference);
        let image_id = engine.image_id(&target.reference).await?;

        let name = target.container_name();
        let spec = target.spec();
        let hash = spec
            .labels
            .get(spec::SPEC_HASH_LABEL)
            .cloned()
            .unwrap_or_default();
        let existing = engine
            .list(&[(meridian_proto::container::APP_LABEL, &target.app)])
            .await?;
        let plan = plan::plan(&name, &image_id, &hash, existing);

        let kept = plan.keep.is_some();
        let id = if let Some(id) = plan.keep {
            id
        } else {
            if let Some(old) = &plan.rename {
                let now = OffsetDateTime::now_utc().unix_timestamp();
                engine
                    .rename(&old.id, &format!("{name}_replaced_{now}"))
                    .await?;
            }
            let id = engine.create(&name, spec).await?;
            if let Err(err) = self.start(&id, &name, &target).await {
                self.discard(&id).await;
                return Err(err);
            }
            tracing::info!(unit = %unit.key, "started {name}");
            id
        };

        let routed = match target.health_path() {
            Some(health_path) => self.switch(&id, &name, &target, health_path).await,
            // A unit whose domains were all taken away must not keep its
            // route to the old containers, which are about to stop.
            None => self
                .proxy
                .remove(&target.app)
                .await
                .map_err(DeployError::from),
        };
        if let Err(err) = routed {
            if !kept && !err.is_live() {
                self.discard(&id).await;
            }
            return Err(err);
        }

        // Whatever still routes to the old containers stops first.
        let old: Vec<&str> = plan
            .stop
            .iter()
            .chain(&plan.rename)
            .map(|c| c.id.as_str())
            .collect();
        self.proxy.unroute(&old).await?;
        for old in &plan.stop {
            engine.retire(&old.id, STOP_TIMEOUT).await?;
        }
        // The container renamed out of the way already stopped, maybe by
        // failing: it stays, so it mustn't come back on a reboot either.
        if let Some(old) = plan.rename.as_ref().filter(|c| c.state != State::Running) {
            engine.no_restart(&old.id).await?;
        }
        for old in &plan.prune {
            engine.remove(&old.id).await?;
        }
        remove_images(engine, &plan.prune, &image_id).await;
        Ok(())
    }

    /// Starts a new container. The proxy health-checks one with domains; one
    /// without must stay up for [`SETTLE`] and, if its image has a health
    /// check, pass it.
    async fn start(&self, id: &str, name: &str, target: &Target<'_>) -> Result<(), DeployError> {
        self.engine.start(id).await?;
        if target.health_path().is_some() {
            return Ok(());
        }
        self.sleep(SETTLE, name).await?;
        let deadline = tokio::time::Instant::now() + HEALTH_TIMEOUT;
        loop {
            let name = || name.to_owned();
            let container = self
                .engine
                .inspect(id)
                .await?
                .ok_or_else(|| DeployError::Gone { name: name() })?;
            if container.state != State::Running {
                return Err(DeployError::Exited {
                    name: name(),
                    state: container.state,
                });
            }
            match container.health {
                None | Some(Health::Healthy) => return Ok(()),
                Some(Health::Unhealthy) => return Err(DeployError::Unhealthy { name: name() }),
                Some(health @ Health::Starting) if tokio::time::Instant::now() > deadline => {
                    return Err(DeployError::NotHealthy {
                        name: name(),
                        health,
                    });
                }
                Some(Health::Starting) => self.sleep(HEALTH_INTERVAL, &name()).await?,
            }
        }
    }

    /// Points the unit's proxy service at container `id`. When `meridian-proxy
    /// deploy` fails, the proxy is asked what it routes to before anything is
    /// discarded: it may have switched.
    async fn switch(
        &self,
        id: &str,
        name: &str,
        target: &Target<'_>,
        health_path: &str,
    ) -> Result<(), DeployError> {
        let service = &target.app;
        let to = format!("{}:{}", short(id), target.unit.port);
        let switch = super::proxy::Switch {
            service,
            target: &to,
            hosts: &target.unit.domains,
            health_path,
            health_timeout: spec::HEALTH_TIMEOUT,
        };
        let Err(err) = self.proxy.deploy(&switch, self.shutdown).await else {
            tracing::info!(unit = %target.unit.key, "switched {service} to {to}");
            return Ok(());
        };
        match self.proxy.target(service).await {
            Err(list) => Err(DeployError::OutcomeUnknown {
                switch: report(&err),
                list: report(&list),
                name: name.to_owned(),
                target: to,
            }),
            Ok(Some(current)) if current == to => Err(DeployError::SwitchedNotFinished {
                service: service.clone(),
                target: to,
            }),
            Ok(_) => Err(err.into()),
        }
    }

    async fn sleep(&self, duration: Duration, name: &str) -> Result<(), DeployError> {
        self.shutdown
            .run_until_cancelled(tokio::time::sleep(duration))
            .await
            .ok_or_else(|| DeployError::Cancelled {
                name: name.to_owned(),
            })
    }

    /// Stops and removes a failed new container, even once the deploy was
    /// interrupted. Best effort: the deploy's own error is what matters.
    async fn discard(&self, id: &str) {
        let discard = async {
            if let Err(err) = self.engine.stop(id, STOP_TIMEOUT).await {
                tracing::warn!("discard {}: {}", short(id), report(&err));
            }
            if let Err(err) = self.engine.remove(id).await {
                tracing::warn!("discard {}: {}", short(id), report(&err));
            }
        };
        if tokio::time::timeout(DISCARD_TIMEOUT, discard)
            .await
            .is_err()
        {
            tracing::warn!(
                "discard {}: gave up after {}s",
                short(id),
                DISCARD_TIMEOUT.as_secs()
            );
        }
    }
}

/// Removes the images of `removed` containers, other than `serving`, that
/// no container uses any more. Best effort: Docker keeps one still in use,
/// and a failure only leaves disk taken.
async fn remove_images(engine: &Engine, removed: &[Summary], serving: &str) {
    let mut images: Vec<&str> = removed
        .iter()
        .map(|old| old.image_id.as_str())
        .filter(|image| !image.is_empty() && *image != serving)
        .collect();
    images.sort_unstable();
    images.dedup();
    for image in images {
        if let Err(err) = engine.remove_image(image).await {
            tracing::warn!("{}", report(&err));
        }
    }
}
