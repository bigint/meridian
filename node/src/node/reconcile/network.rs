use std::time::Duration;

use meridian_proto::node::PROXY_PEER_PORT;
use meridian_proto::node::mesh::WireGuard;
use meridian_proto::proxy::Mesh;
use meridian_proto::runtime::report;

use super::{Node, PassError};
use crate::node::proxy::{NETWORK, ProxyError};
use crate::node::state::Offline;

// Reapplied so rules lost to Docker or ufw restarts, and peers lost with meridian0, come back.
const FIREWALL_REAPPLY: Duration = Duration::from_secs(60);

impl Node {
    // The firewall applies even when the network fails, so isolation rules stay current.
    pub(super) async fn apply_network(&mut self, subnet: Option<&str>) -> Result<(), PassError> {
        let network = self.serve_network(subnet).await;
        self.guard().await?;
        network
    }

    pub(super) async fn guard(&mut self) -> Result<(), PassError> {
        let bridge = self.gateway.map(|_| NETWORK);
        match &self.firewall_applied {
            Some((applied_bridge, at)) if *applied_bridge == bridge => {
                if at.elapsed() >= FIREWALL_REAPPLY {
                    if let Err(err) = self.write_firewall(bridge).await {
                        self.check_cancelled()?;
                        tracing::warn!("firewall: {}", report(&err));
                    } else {
                        self.firewall_applied = Some((bridge, tokio::time::Instant::now()));
                    }
                }
            }
            _ => {
                self.write_firewall(bridge).await?;
                tracing::info!(
                    "firewall applied{}",
                    bridge.map_or_default(|bridge| format!(", private DNS on {bridge}"))
                );
                self.firewall_applied = Some((bridge, tokio::time::Instant::now()));
            }
        }
        Ok(())
    }

    // Rules written without knowing this server's containers would cut each off from its project.
    async fn write_firewall(&mut self, bridge: Option<&'static str>) -> Result<(), PassError> {
        let serving = self.serving().await.ok_or(PassError::Unlisted)?;
        let isolation = self.isolation(&serving);
        let filtered = self.firewall.apply(bridge, &isolation).await?;
        if !filtered {
            tracing::warn!(
                "projects are kept apart between servers only: this server's kernel doesn't show iptables what passes between its own containers; load br_netfilter and set net.bridge.bridge-nf-call-iptables=1, which running the installer again does"
            );
        }
        Ok(())
    }

    /// A mesh that won't apply is only logged: the servers it already reaches stay reached.
    pub(super) async fn keep_mesh(
        &mut self,
        wireguard: Option<&WireGuard>,
    ) -> Result<(), PassError> {
        let Some(wireguard) = wireguard else {
            return Ok(());
        };
        let changed = self
            .wireguard_applied
            .as_ref()
            .is_none_or(|(applied, _)| applied != wireguard);
        let due = changed
            || self
                .wireguard_applied
                .as_ref()
                .is_some_and(|(_, at)| at.elapsed() >= FIREWALL_REAPPLY);
        if !due {
            return Ok(());
        }
        let previous = self.wireguard_applied.as_ref().map(|(applied, _)| applied);
        match self.firewall.join_mesh(wireguard, previous).await {
            Ok(()) => {
                if changed {
                    tracing::info!(
                        address = ?wireguard.address,
                        "the mesh has {} peer(s)",
                        wireguard.peers.len()
                    );
                }
                self.wireguard_applied = Some((wireguard.clone(), tokio::time::Instant::now()));
            }
            Err(err) => {
                self.check_cancelled()?;
                tracing::warn!("mesh: {}", report(&err));
            }
        }
        Ok(())
    }

    pub(super) async fn serve_network(&mut self, subnet: Option<&str>) -> Result<(), PassError> {
        let Some(subnet) = subnet else {
            self.gateway = None;
            self.dns.stop(&self.engine).await;
            return Ok(());
        };
        self.gateway = self
            .engine
            .ensure_network(NETWORK, Some(subnet))
            .await
            .map_err(PassError::Network)?;
        if let Some(gateway) = self.gateway {
            self.dns.serve(&self.engine, gateway, subnet).await;
        } else {
            tracing::warn!("network {NETWORK} has no IPv4 gateway: no private DNS");
            self.dns.stop(&self.engine).await;
        }
        Ok(())
    }

    pub(super) async fn push_routes(&mut self, offline: &Offline) -> Result<(), PassError> {
        if let Err(err) = self.apply_routes(offline.mesh()).await {
            self.check_cancelled()?;
            tracing::warn!("routes: {}", report(&err));
        }
        Ok(())
    }

    async fn apply_routes(&mut self, mesh: Mesh) -> Result<(), ProxyError> {
        let Some(ip) = self.proxy().listener().await? else {
            return Ok(());
        };
        let listener = format!("{ip}:{PROXY_PEER_PORT}");
        if self.state.proxy.as_ref() != Some(&listener) {
            self.state.proxy = Some(listener);
            self.state.proxy_sent = false;
        }
        if self.mesh_applied.as_ref() != Some(&mesh) {
            self.proxy().set_mesh(&mesh).await?;
            tracing::info!(
                region = mesh.region,
                "the proxy routes {} domain(s) to other nodes and trusts {} address(es) of theirs",
                mesh.routes.len(),
                mesh.peers.len()
            );
            self.mesh_applied = Some(mesh);
        }
        Ok(())
    }
}
