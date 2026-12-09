// A unit with a volume never runs two containers at once: two copies must never write one data directory.

mod plan;
mod remove;
mod rollback;
mod spec;
mod start;
mod switch;

use std::collections::HashMap;
use std::net::IpAddr;
use std::time::Duration;

use meridian_proto::container::{PROJECT_ID_LABEL, SERVICE_ID_LABEL};
use meridian_proto::node::Unit;
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio_util::sync::CancellationToken;

use self::plan::Plan;
pub use self::remove::remove;
pub use self::spec::Target;
use super::dns::Dns;
use super::docker::{DockerError, Engine, Health, Restart, Spec, State, Summary};
use super::proxy::{Proxy, ProxyError, STOP_TIMEOUT, SwitchError};
use crate::network::Firewall;

const SETTLE: Duration = Duration::from_secs(5);
const HEALTH_INTERVAL: Duration = Duration::from_secs(1);
// Discarding and restoring run even after an interruption, so they get their own bound.
const DISCARD_TIMEOUT: Duration = Duration::from_secs(60);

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
    #[error(
        "{switch}; outcome unknown (asking the proxy: {list}); kept new container {name} at {target}; run 'docker exec meridian-proxy meridian-proxy list' on the host to see which target is serving"
    )]
    OutcomeUnknown {
        switch: String,
        list: String,
        name: String,
        target: String,
    },
    #[error(
        "deploy interrupted after the proxy switched {service} to {target}; the new version is serving, old versions were not stopped; rerun to finish"
    )]
    SwitchedNotFinished { service: String, target: String },
}

impl DeployError {
    // The proxy routes, or may route, to the new container, so it must stay.
    fn is_live(&self) -> bool {
        matches!(
            self,
            Self::OutcomeUnknown { .. } | Self::SwitchedNotFinished { .. }
        )
    }
}

#[derive(Debug)]
pub struct Deployer<'a> {
    pub engine: &'a Engine,
    pub proxy: Proxy<'a>,
    pub shutdown: &'a CancellationToken,
    pub dns: Option<IpAddr>,
    pub resolver: Option<&'a Dns>,
    pub firewall: &'a Firewall,
}

#[derive(Debug)]
struct Previous {
    id: String,
    restart: Restart,
}

#[derive(Debug)]
struct Launched {
    id: String,
    previous: Option<Previous>,
    vacated: bool,
}

impl Deployer<'_> {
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
        let mut plan = plan::plan(&name, &image_id, &hash, existing);

        let kept = plan.keep.is_some();
        let mut vacated = false;
        let mut previous = None;
        let id = if let Some(id) = plan.keep.take() {
            id
        } else {
            let launched = self
                .launch(&target, &name, spec, plan.rename.as_ref(), all.as_deref())
                .await?;
            vacated = launched.vacated;
            previous = launched.previous;
            launched.id
        };

        if let Err(err) = self.route(&id, &name, &target, kept).await {
            if !kept && !err.is_live() {
                self.discard(&id).await;
                self.restore(previous.as_ref()).await;
            }
            return Err(err);
        }
        self.clear_old(&plan, vacated, &image_id).await
    }

    async fn launch(
        &self,
        target: &Target<'_>,
        name: &str,
        spec: Spec,
        rename: Option<&Summary>,
        all: Option<&[Summary]>,
    ) -> Result<Launched, DeployError> {
        let engine = self.engine;
        let unit = target.unit;
        let mut vacated = false;
        let mut previous = None;
        if let Some(old) = rename {
            let now = OffsetDateTime::now_utc().unix_timestamp();
            engine
                .rename(&old.id, &format!("{name}_replaced_{now}"))
                .await?;
        }
        if let Some(all) = all {
            previous = self.vacate(unit, all).await?;
            vacated = true;
        }
        let id = match engine.create(name, spec).await {
            Ok(id) => id,
            Err(err) => {
                self.restore(previous.as_ref()).await;
                return Err(err.into());
            }
        };
        if let Err(err) = self.start(&id, name, target).await {
            self.discard(&id).await;
            self.restore(previous.as_ref()).await;
            return Err(err);
        }
        tracing::info!(unit = %unit.key, "started {name}");
        Ok(Launched {
            id,
            previous,
            vacated,
        })
    }

    async fn route(
        &self,
        id: &str,
        name: &str,
        target: &Target<'_>,
        kept: bool,
    ) -> Result<(), DeployError> {
        if target.routed() {
            self.switch(id, name, target, !kept).await
        } else {
            // A unit with no domains left must not keep routing to old containers about to stop.
            self.proxy
                .remove(&target.app)
                .await
                .map_err(DeployError::from)
        }
    }

    async fn clear_old(
        &self,
        plan: &Plan,
        vacated: bool,
        image_id: &str,
    ) -> Result<(), DeployError> {
        let engine = self.engine;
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
        // The renamed container already stopped: keep it off on a reboot too.
        if let Some(old) = plan.rename.as_ref().filter(|c| c.state != State::Running) {
            engine.no_restart(&old.id).await?;
        }
        for old in &plan.prune {
            engine.remove(&old.id).await?;
        }
        remove_images(engine, &plan.prune, image_id).await;
        Ok(())
    }
}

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
