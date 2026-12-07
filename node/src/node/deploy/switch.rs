use meridian_proto::runtime::report;

use super::{DeployError, Deployer, HEALTH_INTERVAL, Target};
use crate::node::docker::{Health, State, short};
use crate::node::proxy::STOP_TIMEOUT;

impl Deployer<'_> {
    // A fresh container is watched, so a crash fails the switch at once, not after the whole health timeout.
    pub(super) async fn switch(
        &self,
        id: &str,
        name: &str,
        target: &Target<'_>,
        fresh: bool,
    ) -> Result<(), DeployError> {
        let service = &target.app;
        let to = format!("{}:{}", short(id), target.unit.port);
        let switch = crate::node::proxy::Switch {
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
                // It passed a check just before going down, so the proxy routes to it: start it again.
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
            // A crashing container may restart between looks: only the restart count tells.
            if container.restarts > 0 {
                return DeployError::Restarted { name: name() };
            }
            tokio::time::sleep(HEALTH_INTERVAL).await;
        }
    }
}
