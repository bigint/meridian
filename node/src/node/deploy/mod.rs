//! Deploying a unit, and taking one off the host.
//!
//! A deploy starts the new container beside the old one. A unit with
//! domains then has the proxy health-check the new container and switch its
//! traffic over, failing at once if the container goes down meanwhile; one
//! without waits for its container to settle, and the proxy stops routing
//! it, in case it had domains before. Only then are the old containers
//! stopped, so a failed deploy leaves the old version serving and discards
//! the new container. Stopped containers stay for a rollback, the newest
//! few of them; an older one's image goes with it once nothing uses it.
//!
//! A unit with a volume never runs two containers at once, since two
//! copies must never write one data directory: its deploy stops the old
//! container first, then starts the new one and switches to it. When the
//! new one fails it is discarded and the old one started again, so a failed
//! deploy still leaves the old version serving. The proxy never stopped
//! routing to the old one: it serves again as soon as it is up.

mod plan;
mod remove;
mod spec;

use std::collections::HashMap;
use std::net::{IpAddr, Ipv4Addr};
use std::time::Duration;

use meridian_proto::container::{PROJECT_ID_LABEL, SERVICE_ID_LABEL};
use meridian_proto::node::Unit;
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio_util::sync::CancellationToken;

pub use self::remove::remove;
pub use self::spec::Target;
use super::dns::Dns;
use super::docker::{DockerError, Engine, Health, Restart, State, Summary, short};
use super::proxy::{NETWORK, Proxy, ProxyError, STOP_TIMEOUT, SwitchError};

/// How long a container without domains must stay up after starting.
const SETTLE: Duration = Duration::from_secs(5);
const HEALTH_INTERVAL: Duration = Duration::from_secs(1);
/// How long removing a failed new container may take, and starting the old
/// one of a unit with a volume again: both run even once the deploy was
/// interrupted.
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
    #[error("{name}: container restarted after start")]
    Restarted { name: String },
    #[error("{name}: container is unhealthy")]
    Unhealthy { name: String },
    #[error("{name}: container not healthy after {}s ({})", timeout.as_secs(), health.as_str())]
    NotHealthy {
        name: String,
        timeout: Duration,
        health: Health,
    },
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
#[derive(Debug)]
pub struct Deployer<'a> {
    pub engine: &'a Engine,
    pub proxy: Proxy<'a>,
    pub shutdown: &'a CancellationToken,
    /// The node's private DNS, which new containers ask for every name
    /// Docker's own resolver doesn't know; none on a server with no subnet.
    pub dns: Option<IpAddr>,
    /// That resolver, told of each new container as it starts.
    pub resolver: Option<&'a Dns>,
}

/// The container of a unit with a volume that served until a deploy
/// stopped it, to start again if the new one fails.
#[derive(Debug)]
struct Previous {
    id: String,
    /// Its restart policy, which stopping it turned off.
    restart: Restart,
}

impl Deployer<'_> {
    /// Readies what `unit`'s container needs: the proxy, the image and its
    /// volume. The network is the pass's to make, on this node's subnet,
    /// before any deploy. Gives the image's id.
    async fn prepare(&self, unit: &Unit, target: &Target<'_>) -> Result<String, DeployError> {
        let engine = self.engine;
        self.proxy.ensure(self.shutdown).await?;
        engine
            .pull(
                &target.reference,
                unit.registry_auth.as_ref(),
                self.shutdown,
            )
            .await?;
        tracing::info!(unit = %unit.key, "image {} is here", target.reference);
        let image_id = engine.image_id(&target.reference).await?;
        if let Some(volume) = target.volume() {
            let labels = HashMap::from([
                (SERVICE_ID_LABEL.to_owned(), unit.service.to_string()),
                (PROJECT_ID_LABEL.to_owned(), unit.project.to_string()),
            ]);
            engine.ensure_volume(&volume, labels).await?;
        }
        Ok(image_id)
    }

    /// Brings `unit` up: the proxy first, the image, then the new container
    /// beside the old ones, the switch, and the old ones stopped; for a unit
    /// with a volume, the old ones stopped before the new one starts.
    pub async fn deploy(&self, unit: &Unit) -> Result<(), DeployError> {
        let target = Target::new(unit);
        let engine = self.engine;
        let image_id = self.prepare(unit, &target).await?;

        let name = target.container_name();
        let host_cpus = if target.limits_cpu() {
            engine.cpus().await?
        } else {
            None
        };
        let spec = target.spec(self.dns, host_cpus);
        let hash = spec
            .labels
            .get(spec::SPEC_HASH_LABEL)
            .cloned()
            .unwrap_or_default();
        let existing = engine
            .list(&[(meridian_proto::container::APP_LABEL, &target.app)])
            .await?;
        let all = target.has_volume().then(|| existing.clone());
        let plan = plan::plan(&name, &image_id, &hash, existing);

        let kept = plan.keep.is_some();
        // Set once the old containers of a unit with a volume were stopped
        // for the new one.
        let mut vacated = false;
        let mut previous = None;
        let id = if let Some(id) = plan.keep {
            id
        } else {
            if let Some(old) = &plan.rename {
                let now = OffsetDateTime::now_utc().unix_timestamp();
                engine
                    .rename(&old.id, &format!("{name}_replaced_{now}"))
                    .await?;
            }
            if let Some(all) = &all {
                previous = self.vacate(unit, all).await?;
                vacated = true;
            }
            let id = match engine.create(&name, spec).await {
                Ok(id) => id,
                Err(err) => {
                    self.restore(previous.as_ref()).await;
                    return Err(err.into());
                }
            };
            if let Err(err) = self.start(&id, &name, &target).await {
                self.discard(&id).await;
                self.restore(previous.as_ref()).await;
                return Err(err);
            }
            tracing::info!(unit = %unit.key, "started {name}");
            id
        };

        let routed = if target.routed() {
            self.switch(&id, &name, &target, !kept).await
        } else {
            // A unit whose domains were all taken away must not keep its
            // route to the old containers, which are about to stop.
            self.proxy
                .remove(&target.app)
                .await
                .map_err(DeployError::from)
        };
        if let Err(err) = routed {
            if !kept && !err.is_live() {
                self.discard(&id).await;
                self.restore(previous.as_ref()).await;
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
        if !vacated {
            for old in &plan.stop {
                engine.retire(&old.id, STOP_TIMEOUT).await?;
            }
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

    /// Stops every container of a unit with a volume, `all` of them, before
    /// its new one starts, each with its restart policy off so none comes
    /// back beside the new one on a reboot. Returns the one that was
    /// serving, the newest that was up, to start again if the new one
    /// fails; when stopping fails, it is started again here.
    async fn vacate(&self, unit: &Unit, all: &[Summary]) -> Result<Option<Previous>, DeployError> {
        let engine = self.engine;
        let up = |state: State| matches!(state, State::Running | State::Restarting | State::Paused);
        let serving = all
            .iter()
            .filter(|container| up(container.state))
            .max_by(|a, b| a.created.cmp(&b.created).then_with(|| a.name.cmp(&b.name)));
        let previous = match serving {
            Some(container) => engine
                .inspect(&container.id)
                .await?
                .map(|details| Previous {
                    id: container.id.clone(),
                    restart: details.restart,
                }),
            None => None,
        };
        for container in all {
            let stopped = if up(container.state) {
                engine.retire(&container.id, STOP_TIMEOUT).await
            } else {
                engine.no_restart(&container.id).await
            };
            if let Err(err) = stopped {
                self.restore(previous.as_ref()).await;
                return Err(err.into());
            }
        }
        if let Some(previous) = &previous {
            tracing::info!(
                unit = %unit.key,
                "stopped {} before starting the new version: it has a volume",
                short(&previous.id)
            );
        }
        Ok(previous)
    }

    /// Starts the container a unit with a volume served from before a failed
    /// deploy again, with its restart policy back, even once the deploy was
    /// interrupted. Best effort: the deploy's own error is what matters.
    async fn restore(&self, previous: Option<&Previous>) {
        let Some(previous) = previous else {
            return;
        };
        let id = short(&previous.id);
        let restore = async {
            self.engine
                .set_restart(&previous.id, previous.restart)
                .await?;
            self.engine.start(&previous.id).await
        };
        match tokio::time::timeout(DISCARD_TIMEOUT, restore).await {
            Ok(Ok(())) => tracing::info!("started {id} again"),
            Ok(Err(err)) => tracing::warn!("start {id} again: {}", report(&err)),
            Err(_) => tracing::warn!(
                "start {id} again: gave up after {}s",
                DISCARD_TIMEOUT.as_secs()
            ),
        }
    }

    /// Starts a new container. The proxy health-checks one with domains; one
    /// without must stay up for [`SETTLE`] and, if its image has a health
    /// check, pass it within the unit's health check timeout.
    async fn start(&self, id: &str, name: &str, target: &Target<'_>) -> Result<(), DeployError> {
        self.engine.start(id).await?;
        self.admit(id, target).await;
        if target.routed() {
            return Ok(());
        }
        self.sleep(SETTLE, name).await?;
        let timeout = target.health_timeout();
        let deadline = tokio::time::Instant::now() + timeout;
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
                        timeout,
                        health,
                    });
                }
                Some(Health::Starting) => self.sleep(HEALTH_INTERVAL, &name()).await?,
            }
        }
    }

    /// Tells the private DNS the project of container `id`, just started, so
    /// its project's private names resolve while it is health-checked. Best
    /// effort: without its address it is known only once the deploy is done.
    async fn admit(&self, id: &str, target: &Target<'_>) {
        let Some(resolver) = self.resolver else {
            return;
        };
        match self.engine.inspect(id).await {
            Ok(Some(details)) => {
                if let Some(address) = details
                    .addresses
                    .get(NETWORK)
                    .and_then(|address| address.parse::<Ipv4Addr>().ok())
                {
                    resolver.admit(address, target.unit.project).await;
                }
            }
            Ok(None) => {}
            Err(err) => tracing::warn!(unit = %target.unit.key, "{}", report(&err)),
        }
    }

    /// Points the unit's proxy service at container `id` once it passes its
    /// health check. A `fresh` container, one this deploy started, is
    /// watched while the proxy checks it: when it exits, restarts or turns
    /// unhealthy the switch fails at once, not after the whole health check
    /// timeout, which holds up the node's other deploys. It is stopped
    /// first, so the proxy can't switch to it after all. When the switch
    /// fails, the proxy is asked what it routes to before anything is
    /// discarded: it may have switched.
    async fn switch(
        &self,
        id: &str,
        name: &str,
        target: &Target<'_>,
        fresh: bool,
    ) -> Result<(), DeployError> {
        let service = &target.app;
        let to = format!("{}:{}", short(id), target.unit.port);
        let switch = super::proxy::Switch {
            service,
            target: &to,
            hosts: &target.unit.domains,
            health_path: target.health_path(),
            health_timeout: target.health_timeout(),
        };
        let deploy = self.proxy.deploy(&switch, self.shutdown);
        let mut stopped = false;
        let failed = if fresh {
            tokio::select! {
                switched = deploy => switched.err().map(DeployError::from),
                down = self.down(id, name) => {
                    if let Err(err) = self.engine.stop(id, STOP_TIMEOUT).await {
                        tracing::warn!("stop {}: {}", short(id), report(&err));
                    }
                    stopped = true;
                    Some(down)
                }
            }
        } else {
            deploy.await.err().map(DeployError::from)
        };
        let Some(err) = failed else {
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
            Ok(Some(current)) if current == to => {
                // It passed a check just before it went down: the proxy
                // routes to it, so it runs again, as it would have.
                if stopped && let Err(err) = self.engine.start(id).await {
                    tracing::warn!("start {} again: {}", short(id), report(&err));
                }
                Err(DeployError::SwitchedNotFinished {
                    service: service.clone(),
                    target: to,
                })
            }
            Ok(_) => Err(err),
        }
    }

    /// Watches new container `id` while the proxy health-checks it, and
    /// returns why it is down once it exits, restarts, goes, or turns
    /// unhealthy by its image's own check. While it stays up this never
    /// returns: the proxy's check decides, and a shutdown interrupts that.
    async fn down(&self, id: &str, name: &str) -> DeployError {
        let name = || name.to_owned();
        loop {
            let container = match self.engine.inspect(id).await {
                Ok(Some(container)) => container,
                Ok(None) => return DeployError::Gone { name: name() },
                Err(err) => return err.into(),
            };
            if container.state != State::Running {
                return DeployError::Exited {
                    name: name(),
                    state: container.state,
                };
            }
            if matches!(container.health, Some(Health::Unhealthy)) {
                return DeployError::Unhealthy { name: name() };
            }
            // Between two looks a crashing container may be restarted and
            // running again: only its count, from 0 when it was made, tells.
            if container.restarts > 0 {
                return DeployError::Restarted { name: name() };
            }
            tokio::time::sleep(HEALTH_INTERVAL).await;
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
    /// Its image stays, so retrying the deployment pulls nothing; the node
    /// removes it once another deployment of the unit takes its place.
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
