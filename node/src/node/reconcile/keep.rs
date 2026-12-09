use meridian_proto::node::Desired;
use meridian_proto::runtime::report;

use super::serving::Serving;
use super::{Node, PassError};
use crate::node::docker::State as ContainerState;
use crate::node::proxy::ProxyError;
use crate::node::state::Offline;
use crate::node::tunnel;

impl Node {
    pub(super) async fn upgrade_proxy(&mut self) -> Result<(), PassError> {
        let Some(upgrade) = self.proxy().outdated(&self.shutdown).await? else {
            return Ok(());
        };
        if upgrade.beside {
            let upgraded = self.proxy().upgrade(&upgrade, &self.shutdown).await;
            self.check_cancelled()?;
            return Ok(upgraded?);
        }
        let running = tunnel::ours(&self.engine)
            .await
            .map_err(ProxyError::from)?
            .into_iter()
            .filter(|connector| {
                matches!(
                    connector.state,
                    ContainerState::Running | ContainerState::Restarting
                )
            })
            .map(|connector| connector.id);
        for id in running {
            if !self.state.paused.contains(&id) {
                self.state.paused.push(id);
            }
        }
        self.store.save(&self.state).await?;
        let upgraded = match tunnel::pause(&self.engine).await {
            Ok(_) => self.proxy().upgrade(&upgrade, &self.shutdown).await,
            Err(err) => Err(err.into()),
        };
        self.check_cancelled()?;
        if self.keep_proxy().await? {
            self.resume_paused().await;
        }
        self.store.save(&self.state).await?;
        Ok(upgraded?)
    }

    pub(super) async fn keep_serving(&mut self) -> Result<(), PassError> {
        let offline = self.offline.clone();
        let mut serves = None;
        if let Some(offline) = &offline {
            let network = self.serve_network(offline.subnet.as_deref()).await;
            self.logged(network)?;
            let guarded = self.guard().await;
            self.logged(guarded)?;
            self.keep_mesh(offline.wireguard.as_ref()).await?;
            self.revive(&[]).await;
            let serving = self.serving().await;
            serves = self.serves(serving.as_ref());
            self.refresh(offline, serving.as_ref()).await;
        }
        let answers = self.keep_proxy().await?;
        if let Some(offline) = &offline {
            self.push_routes(offline).await?;
        }
        if answers && serves != Some(false) {
            self.resume_paused().await;
        }
        // Back in the tunnel only behind a proxy that answers.
        let held = self
            .hold_tunnel(serves.filter(|&serves| !serves || answers))
            .await;
        self.logged(held)?;
        let saved = self.store.save(&self.state).await;
        self.logged(saved.map_err(PassError::from))
    }

    fn logged(&self, step: Result<(), PassError>) -> Result<(), PassError> {
        if let Err(err) = step {
            self.check_cancelled()?;
            tracing::warn!("{}", report(&err));
        }
        Ok(())
    }

    async fn keep_proxy(&self) -> Result<bool, PassError> {
        let connectors = match tunnel::ours(&self.engine).await {
            Ok(connectors) => connectors,
            Err(err) => {
                tracing::warn!("tunnel: {}", report(&err));
                return Ok(false);
            }
        };
        if connectors.is_empty() && self.state.units.is_empty() {
            return Ok(false);
        }
        if let Err(err) = self.proxy().ensure(&self.shutdown).await {
            self.check_cancelled()?;
            tracing::warn!("proxy: {}", report(&err));
            return Ok(false);
        }
        Ok(true)
    }

    // Only those: a connector Meridian meant to remove stays stopped.
    async fn resume_paused(&mut self) {
        if self.state.paused.is_empty() {
            return;
        }
        tunnel::resume(&self.engine, &self.state.paused).await;
        match tunnel::ours(&self.engine).await {
            Ok(connectors) => self.state.paused.retain(|id| {
                connectors.iter().any(|connector| {
                    connector.id == *id
                        && matches!(
                            connector.state,
                            ContainerState::Created | ContainerState::Exited
                        )
                })
            }),
            Err(err) => tracing::warn!("tunnel: {}", report(&err)),
        }
    }

    // Proxy first: a new node's requests then reach copies on other nodes while its own pull.
    pub(super) async fn tunnel(
        &mut self,
        desired: &Desired,
        offline: &Offline,
        serves: Option<bool>,
    ) -> Result<(), PassError> {
        if desired.tunnel.is_some() {
            if let Err(err) = self.proxy().ensure(&self.shutdown).await {
                self.check_cancelled()?;
                tracing::warn!("tunnel: {}", report(&err));
                return Ok(());
            }
            self.push_routes(offline).await?;
            if serves == Some(false) {
                return self.hold_tunnel(serves).await;
            }
        }
        if !self.state.paused.is_empty() || !self.state.held.is_empty() {
            self.state.paused.clear();
            self.state.held.clear();
            self.store.save(&self.state).await?;
        }
        let applied = tunnel::apply(
            &self.engine,
            desired.tunnel.as_ref(),
            &mut self.tunnel_unwanted,
            &self.shutdown,
        )
        .await;
        if let Err(err) = applied {
            self.check_cancelled()?;
            tracing::warn!("tunnel: {}", report(&err));
        }
        Ok(())
    }

    // True with no units (the proxy forwards to other nodes) or with one running; None when Docker can't say.
    pub(super) fn serves(&self, serving: Option<&Serving>) -> Option<bool> {
        let serving = serving?;
        Some(
            self.state.units.is_empty()
                || self
                    .state
                    .units
                    .values()
                    .any(|record| serving.get(&record.app).is_some()),
        )
    }

    // Out of the tunnel while it holds units but runs none, so Cloudflare sends visitors elsewhere.
    async fn hold_tunnel(&mut self, serves: Option<bool>) -> Result<(), PassError> {
        match serves {
            Some(false) => {
                let mut held = std::mem::take(&mut self.state.paused);
                match tunnel::pause(&self.engine).await {
                    Ok(stopped) if !stopped.is_empty() => {
                        tracing::warn!(
                            "no unit of this server runs: out of the tunnel until one does"
                        );
                        held.extend(stopped);
                    }
                    Ok(_) => {}
                    Err(err) => tracing::warn!("tunnel: {}", report(&err)),
                }
                if held.is_empty() {
                    return Ok(());
                }
                for id in held {
                    if !self.state.held.contains(&id) {
                        self.state.held.push(id);
                    }
                }
            }
            Some(true) if !self.state.held.is_empty() => {
                let held = std::mem::take(&mut self.state.held);
                tunnel::resume(&self.engine, &held).await;
            }
            _ => return Ok(()),
        }
        Ok(self.store.save(&self.state).await?)
    }
}
