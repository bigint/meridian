use std::collections::HashSet;
use std::time::Duration;

use meridian_proto::proxy::client::ControlError;
use meridian_proto::proxy::{DRAIN_TIMEOUT as DRAIN, DeployRequest, Peering, Service};
use reqwest::StatusCode;
use tokio_util::sync::CancellationToken;

use super::{CONTROL_TIMEOUT, Proxy, ProxyError, Switch, SwitchError};
use crate::docker::short;

const CALL_SLACK: Duration = Duration::from_secs(60);
// The proxy gives up this much sooner, so it never switches to a container we're about to discard.
const WAIT_MARGIN: Duration = Duration::from_secs(15);

impl Proxy<'_> {
    pub async fn deploy(
        &self,
        switch: &Switch<'_>,
        shutdown: &CancellationToken,
    ) -> Result<(), SwitchError> {
        let bound = switch.health_timeout + DRAIN + CALL_SLACK;
        let request = DeployRequest {
            target: switch.target.to_owned(),
            hosts: switch.hosts.to_vec(),
            health_path: switch.health_path.map(str::to_owned),
            health_timeout_ms: millis(switch.health_timeout),
            wait_ms: millis(bound.saturating_sub(DRAIN + WAIT_MARGIN)),
        };
        let service = || switch.service.to_owned();
        let call = tokio::time::timeout(bound, self.control.deploy(switch.service, &request));
        match shutdown.run_until_cancelled(call).await {
            None => Err(SwitchError::Cancelled { service: service() }),
            Some(Err(_)) => Err(SwitchError::TimedOut {
                service: service(),
                bound,
            }),
            Some(Ok(Err(source))) => Err(SwitchError::Control {
                service: service(),
                source,
            }),
            Some(Ok(Ok(()))) => Ok(()),
        }
    }

    // Not cancellable: it runs after a deploy was interrupted.
    pub async fn target(&self, service: &str) -> Result<Option<String>, ProxyError> {
        let services: Vec<Service> = self
            .control("list", CONTROL_TIMEOUT, self.control.list())
            .await?;
        Ok(services
            .into_iter()
            .find(|s| s.name == service)
            .map(|s| s.target))
    }

    pub async fn remove(&self, service: &str) -> Result<(), ProxyError> {
        let answer = self.control.remove(service);
        match self
            .control("remove", CONTROL_TIMEOUT + DRAIN, answer)
            .await
        {
            Err(ProxyError::Control {
                source: ControlError::Server { status, .. },
                ..
            }) if status == StatusCode::NOT_FOUND => Ok(()),
            result => result,
        }
    }

    pub async fn unroute(&self, ids: &[&str]) -> Result<(), ProxyError> {
        let hosts: HashSet<&str> = ids.iter().map(|id| short(id)).collect();
        let services: Vec<Service> = self
            .control("list", CONTROL_TIMEOUT, self.control.list())
            .await?;
        for service in services {
            let host = service
                .target
                .rsplit_once(':')
                .map_or(service.target.as_str(), |(host, _)| host);
            if hosts.contains(host) {
                self.remove(&service.name).await?;
            }
        }
        Ok(())
    }

    pub async fn set_peering(&self, peering: &Peering) -> Result<(), ProxyError> {
        self.control(
            "peering",
            CONTROL_TIMEOUT,
            self.control.set_peering(peering),
        )
        .await
    }

    async fn control<T>(
        &self,
        call: &'static str,
        after: Duration,
        answer: impl Future<Output = Result<T, ControlError>>,
    ) -> Result<T, ProxyError> {
        tokio::time::timeout(after, answer)
            .await
            .map_err(|_| ProxyError::TimedOut { call, after })?
            .map_err(|source| ProxyError::Control { call, source })
    }
}

fn millis(duration: Duration) -> u64 {
    u64::try_from(duration.as_millis()).unwrap_or(u64::MAX)
}
