// Steps run in dependency order; while Meridian is unreachable the node keeps serving its last saved state.

use std::collections::hash_map::Entry;
use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::net::{IpAddr, Ipv4Addr};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;
use uuid::Uuid;

use meridian_proto::node::{self, Desired, MAX_ERROR_BYTES, PROXY_PEER_PORT, Unit, UnitStatus};
use meridian_proto::proxy::client::ControlClient;
use meridian_proto::proxy::{Mesh, SOCKET};
use meridian_proto::runtime::report;
use time::OffsetDateTime;
use tokio_util::sync::CancellationToken;

use super::api::{DesiredError, NodeApi};
use super::deploy::{self, Deployer, Target};
use super::dns::Dns;
use super::docker::{DockerError, Engine, State as ContainerState, Summary};
use super::moves::MoveError;
use super::proxy::{self, NETWORK, Proxy, ProxyError};
use super::revive;
use super::state::{self, Lock, Offline, Outcome, State, StateError, Store, UnitRecord};
use super::sweep;
use super::tunnel;
use super::{Config, NodeError, STATE_PATH, user_agent};
use crate::meridian::{Meridian, cut};
use crate::network::{Firewall, NetworkError};

const RETRY_AFTER: Duration = Duration::from_secs(60);
const REQUEST_TIMEOUT: Duration = Duration::from_secs(30);
// Reapplied so rules lost to Tailscale, Docker or ufw restarts come back.
const FIREWALL_REAPPLY: Duration = Duration::from_secs(60);

#[derive(Debug, thiserror::Error)]
pub enum PassError {
    #[error("fetch the desired state")]
    Fetch(#[from] DesiredError),
    #[error("firewall")]
    Firewall(#[from] NetworkError),
    #[error("network {NETWORK}")]
    Network(#[source] DockerError),
    #[error(transparent)]
    State(#[from] StateError),
    #[error("proxy upgrade")]
    ProxyUpgrade(#[from] ProxyError),
    #[error("interrupted")]
    Cancelled,
}

#[derive(Debug, thiserror::Error)]
enum ApplyError {
    #[error("make its volume from the old node's data")]
    Move(#[from] MoveError),
    #[error(transparent)]
    Deploy(#[from] deploy::DeployError),
}

#[derive(Debug)]
pub struct Node {
    pub(super) api: NodeApi,
    pub(super) engine: Engine,
    firewall: Firewall,
    proxy_image: String,
    proxy_control: ControlClient,
    pub(super) shutdown: CancellationToken,
    pub(super) store: Store,
    pub(super) state: State,
    // Held for the node's life: one meridian-node per state file.
    _lock: Lock,
    last: Option<Arc<Desired>>,
    pub(super) offline: Option<Arc<Offline>>,
    offline_store: Store,
    pub(super) reports_held: bool,
    pub(super) connectors_sent: Option<(Vec<node::Connector>, tokio::time::Instant)>,
    pub(super) tailnet_name: Option<String>,
    pub(super) tailscale: Option<crate::network::tailscale::Status>,
    pub(super) tailscale_at: Option<tokio::time::Instant>,
    firewall_applied: Option<(Option<&'static str>, tokio::time::Instant)>,
    mesh_applied: Option<Mesh>,
    dns: Dns,
    gateway: Option<Ipv4Addr>,
    pub(super) volumes_dropped: BTreeSet<Uuid>,
    pub(super) volumes_kept: HashMap<Uuid, String>,
    pub(super) sweep_at: tokio::time::Instant,
}

impl Node {
    pub async fn open(
        config: Config,
        docker: bollard::Docker,
        shutdown: CancellationToken,
    ) -> Result<Self, NodeError> {
        let meridian = Meridian::new(&config.meridian, &user_agent(), Some(REQUEST_TIMEOUT))?;
        let transfer = Meridian::new(&config.meridian, &user_agent(), None)?;
        let holder = format!(
            "meridian-node@{} pid {}",
            config.hostname,
            std::process::id()
        );
        let state_path = Path::new(STATE_PATH);
        let lock = Lock::take(state_path, holder).await?;
        let (offline_store, offline) =
            Store::load_disposable::<Option<Offline>>(state::beside(state_path, ".offline")).await;
        let (store, state) = Store::load(state_path.to_owned()).await?;
        let engine = Engine::new(docker);
        Ok(Self {
            api: NodeApi::new(meridian, transfer),
            engine,
            firewall: Firewall::new(shutdown.clone()),
            dns: Dns::new(config.node_image, shutdown.clone()),
            gateway: None,
            volumes_dropped: BTreeSet::new(),
            volumes_kept: HashMap::new(),
            sweep_at: tokio::time::Instant::now() + sweep::SWEEP_FIRST,
            proxy_image: config.proxy_image,
            proxy_control: ControlClient::new(PathBuf::from(SOCKET)),
            shutdown,
            store,
            state,
            _lock: lock,
            last: None,
            offline: offline.map(Arc::new),
            offline_store,
            reports_held: false,
            connectors_sent: None,
            tailnet_name: crate::env_set("MERIDIAN_TAILNET_NAME"),
            tailscale: None,
            tailscale_at: None,
            firewall_applied: None,
            mesh_applied: None,
        })
    }

    fn proxy(&self) -> Proxy<'_> {
        Proxy {
            engine: &self.engine,
            image: &self.proxy_image,
            control: &self.proxy_control,
            offline: self.offline.as_deref(),
            address: self
                .offline
                .as_deref()
                .and_then(|offline| offline.subnet.as_deref())
                .and_then(proxy::address),
        }
    }

    // Serve saved state before the first fetch, which may be slow to fail while Meridian is unreachable.
    pub async fn start(&mut self) {
        if self.keep_serving().await.is_err() {
            return;
        }
        if let Err(err) = self.upgrade_proxy().await {
            tracing::warn!("{}", report(&err));
        }
        if self.gateway.is_some() {
            self.dns.upgrade(&self.engine).await;
        }
    }

    async fn upgrade_proxy(&mut self) -> Result<(), PassError> {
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

    pub async fn pass(&mut self) -> Result<(), PassError> {
        self.reports_held = false;
        self.flush().await?;

        // After a restart, ask for the whole state so everything is applied again.
        let revision = self
            .last
            .as_ref()
            .and(self.state.revision.as_deref())
            .map(str::to_owned);
        let fetched = self
            .shutdown
            .run_until_cancelled(self.api.desired(revision.as_deref()))
            .await
            .ok_or(PassError::Cancelled)?;
        let fetched = match fetched {
            Ok(fetched) => fetched,
            // keep_serving logs its own failures; the pass reports why it couldn't fetch.
            Err(err) => {
                self.keep_serving().await?;
                return Err(err.into());
            }
        };
        let fresh = fetched.is_some();
        let mut proxy_moved = false;
        if let Some(desired) = fetched {
            self.joined_as(desired.server);
            let offline = Offline::from(&desired);
            proxy_moved =
                self.proxy().address != offline.subnet.as_deref().and_then(proxy::address);
            self.offline_store.save(&offline).await?;
            self.offline = Some(Arc::new(offline));
            self.last = Some(Arc::new(desired));
        }
        let (Some(desired), Some(offline)) = (self.last.clone(), self.offline.clone()) else {
            return Ok(());
        };

        self.apply_network(offline.subnet.as_deref()).await?;
        // A proxy made before its address was known moves to it.
        if proxy_moved && let Err(err) = self.upgrade_proxy().await {
            self.check_cancelled()?;
            tracing::warn!("{}", report(&err));
        }
        let off_version = self.revive(&desired.units).await;
        // Answer names now: after a restart the DNS knows none yet.
        let serving = self.serving().await;
        let serves = self.serves(serving.as_ref());
        self.refresh(&offline, serving.as_ref()).await;
        self.tunnel(&desired, &offline, serves).await?;
        self.restores_over(&desired);
        self.exports(&desired).await?;

        let mut units: Vec<&Unit> = desired.units.iter().collect();
        units.sort_by(|a, b| a.key.cmp(&b.key));
        for unit in &units {
            if self.due(unit, &off_version) {
                self.apply(unit, &offline).await?;
            }
        }

        let wanted: BTreeSet<&str> = units.iter().map(|unit| unit.key.as_str()).collect();
        let wanted_services: BTreeSet<Uuid> = units.iter().map(|unit| unit.service).collect();
        let removes: BTreeSet<&str> = desired.remove.iter().map(String::as_str).collect();
        for key in removes {
            if wanted.contains(key) {
                continue;
            }
            let record = match self.state.units.get(key) {
                Some(record) => retry_due(record).then(|| record.clone()),
                // Only on a fresh state: each lookup costs a Docker call.
                None if fresh => self.orphan(key, &wanted_services).await,
                None => None,
            };
            let Some(record) = record else {
                continue;
            };
            self.remove(key, record).await?;
        }
        self.drop_volumes(&desired).await;
        self.check_cancelled()?;

        // Again: a first deploy may have just made the proxy.
        self.push_routes(&offline).await?;

        let serving = self.serving().await;
        self.refresh(&offline, serving.as_ref()).await;

        // Only now is the revision safe to send back as the ETag.
        self.state.revision = Some(desired.revision.clone());
        self.store.save(&self.state).await?;
        self.sweep().await;
        Ok(self.flush().await?)
    }

    pub(super) fn check_cancelled(&self) -> Result<(), PassError> {
        if self.shutdown.is_cancelled() {
            return Err(PassError::Cancelled);
        }
        Ok(())
    }

    async fn keep_serving(&mut self) -> Result<(), PassError> {
        let offline = self.offline.clone();
        let mut serves = None;
        if let Some(offline) = &offline {
            let network = self.serve_network(offline.subnet.as_deref()).await;
            self.logged(network)?;
            let guarded = self.guard().await;
            self.logged(guarded)?;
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
    async fn tunnel(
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
        let applied = tunnel::apply(&self.engine, desired.tunnel.as_ref(), &self.shutdown).await;
        if let Err(err) = applied {
            self.check_cancelled()?;
            tracing::warn!("tunnel: {}", report(&err));
        }
        Ok(())
    }

    // True with no units (the proxy forwards to other nodes) or with one running; None when Docker can't say.
    fn serves(&self, serving: Option<&Serving>) -> Option<bool> {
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

    // A new server id means this one was deleted and rejoined: apply and report everything again.
    fn joined_as(&mut self, server: Uuid) {
        if self.state.server.is_some_and(|was| was != server) {
            tracing::info!("joined again as server {server}: reporting every unit afresh");
            for record in self.state.units.values_mut() {
                record.fingerprint.clear();
            }
            self.state.proxy_sent = false;
        }
        self.state.server = Some(server);
    }

    // Also gives the units whose service runs another version, which `due` deploys again.
    async fn revive(&self, units: &[Unit]) -> BTreeSet<String> {
        // A service moving off this node stays stopped.
        let apps: BTreeSet<&str> = self
            .state
            .units
            .values()
            .filter(|record| !self.state.exporting.contains_key(&record.service))
            .map(|record| record.app.as_str())
            .filter(|app| app.starts_with(meridian_proto::container::APP_PREFIX))
            .collect();
        if apps.is_empty() && units.is_empty() {
            return BTreeSet::new();
        }
        let containers = match self
            .engine
            .list_labelled(meridian_proto::container::APP_LABEL)
            .await
        {
            Ok(containers) => containers,
            Err(err) => {
                tracing::warn!("look at the units' containers: {}", report(&err));
                return BTreeSet::new();
            }
        };
        revive::revive(&self.engine, &apps, &containers).await;
        off_version(units, &containers)
    }

    fn due(&self, unit: &Unit, off_version: &BTreeSet<String>) -> bool {
        if self.restore_due(unit) && self.state.units.get(&unit.key).is_none_or(retry_due) {
            return true;
        }
        match self.state.units.get(&unit.key) {
            Some(record) if record.fingerprint == unit.fingerprint => match record.outcome {
                Outcome::Failed { .. } => retry_due(record),
                Outcome::Succeeded => {
                    let off = off_version.contains(&unit.key);
                    if off {
                        tracing::info!(
                            unit = %unit.key,
                            "runs another version than its deployment's: deploying it again"
                        );
                    }
                    off
                }
            },
            _ => true,
        }
    }

    // Meridian waits for a removal report even when this node has no record, such as after lost state.
    async fn orphan(&self, key: &str, wanted: &BTreeSet<Uuid>) -> Option<UnitRecord> {
        let (app, _replica) = key.rsplit_once('-')?;
        let service = meridian_proto::container::service_of_app(app)
            .filter(|service| !wanted.contains(service))?;
        let containers = match self
            .engine
            .list(&[(meridian_proto::container::APP_LABEL, app)])
            .await
        {
            Ok(containers) => containers,
            Err(err) => {
                tracing::warn!(unit = %key, "look for its containers: {}", report(&err));
                return None;
            }
        };
        let newest = containers.iter().max_by_key(|c| c.created);
        let deployment = newest
            .and_then(|c| c.labels.get(meridian_proto::container::DEPLOYMENT_ID_LABEL))
            .and_then(|id| id.parse().ok())
            .unwrap_or_default();
        if newest.is_some() {
            tracing::info!(unit = %key, "not in the state, but its containers are on the host");
        } else {
            tracing::info!(unit = %key, "not in the state, and none of its containers are on the host");
        }
        Some(UnitRecord {
            service,
            deployment,
            app: app.to_owned(),
            fingerprint: String::new(),
            outcome: Outcome::Succeeded,
            error: None,
            address: None,
            image: None,
        })
    }

    // The firewall applies even when the network fails, so isolation rules stay current.
    async fn apply_network(&mut self, subnet: Option<&str>) -> Result<(), PassError> {
        let network = self.serve_network(subnet).await;
        self.guard().await?;
        network
    }

    async fn guard(&mut self) -> Result<(), PassError> {
        let bridge = self.gateway.map(|_| NETWORK);
        match &self.firewall_applied {
            Some((applied_bridge, at)) if *applied_bridge == bridge => {
                if at.elapsed() >= FIREWALL_REAPPLY {
                    if let Err(err) = self.firewall.apply(bridge).await {
                        self.check_cancelled()?;
                        tracing::warn!("firewall: {}", report(&err));
                    } else {
                        self.firewall_applied = Some((bridge, tokio::time::Instant::now()));
                    }
                }
            }
            _ => {
                self.firewall.apply(bridge).await?;
                tracing::info!(
                    "firewall applied{}",
                    bridge.map_or_default(|bridge| format!(", private DNS on {bridge}"))
                );
                self.firewall_applied = Some((bridge, tokio::time::Instant::now()));
            }
        }
        Ok(())
    }

    async fn serve_network(&mut self, subnet: Option<&str>) -> Result<(), PassError> {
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

    async fn apply(&mut self, unit: &Unit, offline: &Offline) -> Result<(), PassError> {
        let fingerprint = unit.fingerprint.clone();
        let Target { app, reference, .. } = Target::new(unit);
        let previous = self.state.units.get(&unit.key);
        // Whatever served it still does while the new version starts.
        let address = previous.and_then(|record| record.address.clone());
        // Nothing else would ever remove the last apply's image.
        let replaced = previous
            .and_then(|record| record.image.clone())
            .filter(|image| *image != reference);
        // The last unit's outcome goes in the same post as this one's start.
        self.record(
            &unit.key,
            unit.deployment,
            UnitStatus::Applying,
            None,
            address.as_deref(),
        );
        self.flush().await?;
        tracing::info!(
            unit = %unit.key,
            "applying deployment {} ({})",
            unit.deployment,
            unit.image
        );

        let restored = self.restore(unit).await;
        self.check_cancelled()?;
        self.store.save(&self.state).await?;
        let deployed: Result<(), ApplyError> = match restored {
            Ok(()) => Deployer {
                engine: &self.engine,
                proxy: self.proxy(),
                shutdown: &self.shutdown,
                dns: self.gateway.map(IpAddr::V4),
                resolver: self.gateway.is_some().then_some(&self.dns),
            }
            .deploy(unit)
            .await
            .map_err(ApplyError::from),
            Err(err) => Err(err.into()),
        };
        // Interrupted: the state stays, so the next run applies the unit again.
        self.check_cancelled()?;
        // Docker keeps it while a container still uses it.
        if let Some(image) = replaced
            && let Err(err) = self.engine.remove_image(&image).await
        {
            tracing::warn!(unit = %unit.key, "{}", report(&err));
        }

        let (outcome, error) = match deployed {
            Ok(()) => {
                tracing::info!(unit = %unit.key, "succeeded");
                (Outcome::Succeeded, None)
            }
            Err(err) => {
                let error = cut(&report(&err), MAX_ERROR_BYTES).to_owned();
                tracing::warn!(unit = %unit.key, "failed: {error}");
                let at = OffsetDateTime::now_utc();
                (Outcome::Failed { at }, Some(error))
            }
        };
        let serving = self.serving().await;
        let address = serving
            .as_ref()
            .and_then(|serving| serving.get(&app))
            .map(ToString::to_string);
        self.record(
            &unit.key,
            unit.deployment,
            outcome.status(),
            error.as_deref(),
            address.as_deref(),
        );
        self.state.units.insert(
            unit.key.clone(),
            UnitRecord {
                service: unit.service,
                deployment: unit.deployment,
                app,
                fingerprint,
                outcome,
                error,
                address,
                image: Some(reference),
            },
        );
        self.refresh(offline, serving.as_ref()).await;
        Ok(self.store.save(&self.state).await?)
    }

    async fn serving(&self) -> Option<Serving> {
        let containers = match self
            .engine
            .list_labelled(meridian_proto::container::APP_LABEL)
            .await
        {
            Ok(containers) => containers,
            Err(err) => {
                tracing::warn!("look for the serving containers: {}", report(&err));
                return None;
            }
        };
        let mut newest: HashMap<String, (i64, Ipv4Addr)> = HashMap::new();
        let mut every: HashMap<String, Vec<Ipv4Addr>> = HashMap::new();
        for container in containers {
            if container.state != ContainerState::Running {
                continue;
            }
            let Some(app) = container.labels.get(meridian_proto::container::APP_LABEL) else {
                continue;
            };
            let Some(address) = container
                .addresses
                .get(NETWORK)
                .and_then(|address| address.parse::<Ipv4Addr>().ok())
            else {
                continue;
            };
            every.entry(app.clone()).or_default().push(address);
            match newest.entry(app.clone()) {
                Entry::Vacant(entry) => {
                    entry.insert((container.created, address));
                }
                Entry::Occupied(mut entry) if entry.get().0 < container.created => {
                    entry.insert((container.created, address));
                }
                Entry::Occupied(_) => {}
            }
        }
        Some(Serving {
            newest: newest
                .into_iter()
                .map(|(app, (_, address))| (app, address))
                .collect(),
            every,
        })
    }

    // Failed units are reported too: the old container still serves.
    async fn refresh(&mut self, offline: &Offline, serving: Option<&Serving>) {
        let Some(serving) = serving else {
            return;
        };
        let mut moved = Vec::new();
        for (key, record) in &mut self.state.units {
            let address = serving.get(&record.app).map(ToString::to_string);
            if address != record.address {
                record.address.clone_from(&address);
                moved.push((
                    key.clone(),
                    record.deployment,
                    record.outcome.status(),
                    record.error.clone(),
                    address,
                ));
            }
        }
        for (key, deployment, status, error, address) in moved {
            tracing::info!(unit = %key, "served from {:?}", address);
            self.record(
                &key,
                deployment,
                status,
                error.as_deref(),
                address.as_deref(),
            );
        }

        if self.gateway.is_none() {
            return;
        }
        // The resolver answers a container only its own project's names.
        let mut local: BTreeMap<Uuid, BTreeMap<String, Vec<Ipv4Addr>>> = BTreeMap::new();
        let mut callers: HashMap<Ipv4Addr, Uuid> = HashMap::new();
        for (&service, private) in &offline.private {
            let addresses = local
                .entry(private.project)
                .or_default()
                .entry(private.name.clone())
                .or_default();
            let app = meridian_proto::container::app_name(service);
            if let Some(&address) = serving.get(&app) {
                addresses.push(address);
            }
            for &address in serving.every.get(&app).into_iter().flatten() {
                callers.insert(address, private.project);
            }
        }
        self.dns.update(&local, &offline.internal, callers).await;
    }

    // A unit whose app isn't a service's is only forgotten: its containers are someone else's.
    async fn remove(&mut self, key: &str, mut record: UnitRecord) -> Result<(), PassError> {
        let removed = if record
            .app
            .starts_with(meridian_proto::container::APP_PREFIX)
        {
            deploy::remove(&self.engine, self.proxy(), &record.app).await
        } else {
            tracing::info!(unit = %key, "not a service's (app {:?}); forgotten, left running", record.app);
            Ok(())
        };
        self.check_cancelled()?;
        match removed {
            Ok(()) => {
                // A failed deployment's image, which no removed container took with it.
                if let Some(image) = &record.image
                    && let Err(err) = self.engine.remove_image(image).await
                {
                    tracing::warn!(unit = %key, "{}", report(&err));
                }
                self.state.units.remove(key);
                self.record(key, record.deployment, UnitStatus::Removed, None, None);
                self.store.save(&self.state).await?;
                tracing::info!(unit = %key, "removed");
            }
            Err(err) => {
                let error = cut(&report(&err), MAX_ERROR_BYTES).to_owned();
                tracing::warn!(unit = %key, "remove failed: {error}");
                record.outcome = Outcome::Failed {
                    at: OffsetDateTime::now_utc(),
                };
                record.error = Some(error.clone());
                self.record(
                    key,
                    record.deployment,
                    UnitStatus::Failed,
                    Some(&error),
                    record.address.as_deref(),
                );
                self.state.units.insert(key.to_owned(), record);
                self.store.save(&self.state).await?;
            }
        }
        Ok(())
    }

    async fn push_routes(&mut self, offline: &Offline) -> Result<(), PassError> {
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

fn off_version(units: &[Unit], containers: &[Summary]) -> BTreeSet<String> {
    use meridian_proto::container::{APP_LABEL, VERSION_LABEL};
    let mut running: HashMap<&str, Vec<&str>> = HashMap::new();
    for container in containers {
        if container.state != ContainerState::Running {
            continue;
        }
        let Some(app) = container.labels.get(APP_LABEL) else {
            continue;
        };
        let version = container
            .labels
            .get(VERSION_LABEL)
            .map_or("", String::as_str);
        running.entry(app).or_default().push(version);
    }
    units
        .iter()
        .filter(|unit| {
            let target = Target::new(unit);
            running
                .get(target.app.as_str())
                .is_some_and(|versions| versions.iter().any(|v| *v != target.version))
        })
        .map(|unit| unit.key.clone())
        .collect()
}

fn retry_due(record: &UnitRecord) -> bool {
    match record.outcome {
        Outcome::Succeeded => true,
        Outcome::Failed { at } => OffsetDateTime::now_utc() >= at + RETRY_AFTER,
    }
}

#[derive(Debug)]
struct Serving {
    newest: HashMap<String, Ipv4Addr>,
    every: HashMap<String, Vec<Ipv4Addr>>,
}

impl Serving {
    fn get(&self, app: &str) -> Option<&Ipv4Addr> {
        self.newest.get(app)
    }
}
