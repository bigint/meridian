use std::net::Ipv4Addr;
use std::time::Duration;

use meridian_proto::runtime::report;

use super::{DeployError, Deployer, HEALTH_INTERVAL, SETTLE, Target};
use crate::node::docker::{Health, State};
use crate::node::proxy::NETWORK;

impl Deployer<'_> {
    pub(super) async fn start(
        &self,
        id: &str,
        name: &str,
        target: &Target<'_>,
    ) -> Result<(), DeployError> {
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

    // So its project's names resolve while it is health-checked.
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

    async fn sleep(&self, duration: Duration, name: &str) -> Result<(), DeployError> {
        self.shutdown
            .run_until_cancelled(tokio::time::sleep(duration))
            .await
            .ok_or_else(|| DeployError::Cancelled {
                name: name.to_owned(),
            })
    }
}
