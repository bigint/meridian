use meridian_proto::node::Unit;
use meridian_proto::runtime::report;

use super::{DISCARD_TIMEOUT, DeployError, Deployer, Previous};
use crate::node::docker::{State, Summary, short};
use crate::node::proxy::STOP_TIMEOUT;

impl Deployer<'_> {
    // Restart policies go off first so none comes back beside the new one on a reboot.
    pub(super) async fn vacate(
        &self,
        unit: &Unit,
        all: &[Summary],
    ) -> Result<Option<Previous>, DeployError> {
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

    pub(super) async fn restore(&self, previous: Option<&Previous>) {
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

    // The image stays, so a retry pulls nothing.
    pub(super) async fn discard(&self, id: &str) {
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
