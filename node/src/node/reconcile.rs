//! One pass of `meridian-node`: fetch the desired state, then make the host
//! match it, in an order where each step has what it needs: the units'
//! network and the private DNS on it, the firewall, which lets the private
//! DNS's questions in from that network's bridge, the private names the DNS
//! answers, the proxy with its remote routes and peers, the
//! tunnel connector, each unit that changed, each unit to remove, the
//! volumes of deleted services, the proxy's remote routes again, and last
//! where each unit is served, for the reports and the private DNS.
//!
//! While Meridian can't be reached, the node keeps serving what it last
//! asked for, after a restart or a reboot too: the firewall, the private DNS,
//! the proxy with its remote routes and the tunnel connector, from what was
//! saved of it, and starts again the units the host or Docker stopped. It
//! starts serving that before its first fetch.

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

/// How long a failed unit waits before it is tried again.
const RETRY_AFTER: Duration = Duration::from_secs(60);
/// Each request to Meridian's whole time.
const REQUEST_TIMEOUT: Duration = Duration::from_secs(30);
/// How often an unchanged firewall is applied again, so a rule lost on the
/// host (Tailscale or Docker restarting, ufw reloading) comes back.
const FIREWALL_REAPPLY: Duration = Duration::from_secs(60);

/// Why a pass stopped short. The next pass starts over.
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

/// Why a unit didn't apply.
#[derive(Debug, thiserror::Error)]
enum ApplyError {
    #[error("make its volume from the old node's data")]
    Move(#[from] MoveError),
    #[error(transparent)]
    Deploy(#[from] deploy::DeployError),
}

/// What a node holds between passes.
#[derive(Debug)]
pub struct Node {
    pub(super) api: NodeApi,
    pub(super) engine: Engine,
    firewall: Firewall,
    proxy_image: String,
    /// The proxy's control socket.
    proxy_control: ControlClient,
    pub(super) shutdown: CancellationToken,
    pub(super) store: Store,
    pub(super) state: State,
    /// Kept for the node's life: no other `meridian-node` uses this state.
    _lock: Lock,
    /// The last desired state Meridian served; none until this process
    /// has fetched one.
    last: Option<Arc<Desired>>,
    /// What this server keeps serving while Meridian can't be reached, from
    /// the last desired state fetched, by this process or an earlier one;
    /// none before the first.
    pub(super) offline: Option<Arc<Offline>>,
    /// Where [`Node::offline`] is saved.
    offline_store: Store,
    /// A report failed this pass: send no more in it.
    pub(super) reports_held: bool,
    /// The tunnel connectors Meridian last took from this process, and
    /// when.
    pub(super) connectors_sent: Option<(Vec<node::Connector>, tokio::time::Instant)>,
    /// This server's MagicDNS name, from `MERIDIAN_TAILNET_NAME`, which
    /// the installer sets: every report carries it, so the other servers
    /// reach this one at the name it has now.
    pub(super) tailnet_name: Option<String>,
    /// What Tailscale last said of this server, for the reports, and when
    /// it was asked.
    pub(super) tailscale: Option<crate::network::tailscale::Status>,
    pub(super) tailscale_at: Option<tokio::time::Instant>,
    /// The bridge the last successful firewall apply let the private DNS's
    /// questions in from, and when.
    firewall_applied: Option<(Option<&'static str>, tokio::time::Instant)>,
    /// The mesh the proxy last took from this process.
    mesh_applied: Option<Mesh>,
    /// The private DNS, on a node.
    dns: Dns,
    /// The units' network's gateway, where the private DNS listens, which
    /// new containers are made with as their DNS server; none on a server
    /// that runs no units.
    gateway: Option<Ipv4Addr>,
    /// Deleted services whose volume this process found gone or deleted,
    /// so it isn't looked for again.
    pub(super) volumes_dropped: BTreeSet<Uuid>,
    /// Why each deleted service's volume was last kept, so the reason is
    /// logged once and not every pass.
    pub(super) volumes_kept: HashMap<Uuid, String>,
    /// When the next sweep is due.
    pub(super) sweep_at: tokio::time::Instant,
}

impl Node {
    /// Takes the state's lock and loads the state.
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

    /// Serves what was saved of the last desired state at once, as
    /// [`Node::keep_serving`] does, so after a reboot the containers have
    /// their private DNS and the node is in the tunnel before the first
    /// fetch, which may take a while to fail while Meridian can't be
    /// reached. Then brings the proxy to the configured image before any
    /// deploy, [`Node::upgrade_proxy`], and the private DNS to this
    /// release's; a failed upgrade is only logged.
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

    /// Replaces the proxy with one from the configured image when
    /// [`Proxy::outdated`] says so. When the new one starts beside the old
    /// one, the node stays in the tunnel. Else this node's tunnel
    /// connectors stop first, so Cloudflare sends its requests to the other
    /// nodes until a proxy answers again, and are noted in the state,
    /// [`State::paused`], before they do. They start again behind whichever
    /// proxy answers then, the new one or one from the old image; when none
    /// does, or the upgrade was cut short, [`Node::keep_serving`] starts
    /// them once one does, while Meridian can't be reached too.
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

    /// Sends what Meridian hasn't taken yet, fetches the desired state,
    /// applies each unit that changed or is due for a retry, removes each
    /// listed unit it knows, and reports as it goes. A failed fetch deploys
    /// and removes nothing: the node keeps serving what it last fetched.
    pub async fn pass(&mut self) -> Result<(), PassError> {
        self.reports_held = false;
        self.flush().await?;

        // After a restart nothing is in memory: ask for the whole desired
        // state, so the firewall, the tunnel and the proxy's routes are applied
        // again and failed units retried.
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
            // keep_serving logs whatever else fails, so the pass reports
            // why it couldn't fetch.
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
        // A proxy made before its address was known, such as when what was
        // saved couldn't be read, or on the subnet before, moves to it.
        if proxy_moved && let Err(err) = self.upgrade_proxy().await {
            self.check_cancelled()?;
            tracing::warn!("{}", report(&err));
        }
        let off_version = self.revive(&desired.units).await;
        // The private DNS answers from here on, not only once the deploys
        // below are done: after a restart it knows no name yet.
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
                // Only on a fresh desired state: looking costs a Docker
                // call per key, and an unchanged one was looked at.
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

        // Every unit in it was applied or failed: only now is its revision
        // safe to send back as the ETag.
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

    /// While Meridian can't be reached, keeps serving what it last asked
    /// for, from what was saved of it after a restart or a reboot too: the
    /// firewall, applied again every [`FIREWALL_REAPPLY`], the private DNS
    /// with its names, which every unit's container resolves every name
    /// through, the proxy with its remote routes and peers, and the tunnel
    /// connectors a proxy upgrade stopped. The proxy and those connectors
    /// need nothing saved: they are kept too when what was saved couldn't
    /// be read. No unit is deployed or removed, but one the host or Docker
    /// stopped is started again. Each step that fails is only logged, so the
    /// others still run; only an interruption stops them.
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

    /// Logs a step's failure, so the steps after it still run; fails only
    /// when the node is stopping.
    fn logged(&self, step: Result<(), PassError>) -> Result<(), PassError> {
        if let Err(err) = step {
            self.check_cancelled()?;
            tracing::warn!("{}", report(&err));
        }
        Ok(())
    }

    /// Makes the proxy run and answer on a node in the tunnel or that runs
    /// units; whether it does.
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

    /// Starts again the tunnel connectors a proxy upgrade stopped,
    /// [`State::paused`], for a proxy that answers, and forgets each one
    /// that runs again or is gone. Only those: a connector Meridian meant
    /// to remove, left stopped when that failed, stays stopped. The caller
    /// saves the state.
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

    /// Runs the tunnel connector `desired` asks for, or removes it. The
    /// proxy runs first, with `offline`'s remote routes, before the
    /// connector starts: on a new node, whose own copies take a while to
    /// pull and start, every request Cloudflare sends it then reaches a
    /// copy on another node. A connector that won't start holds back no
    /// unit: it is tried again next pass. From then on, `desired` decides
    /// which connectors run, not what a proxy upgrade stopped. While the
    /// node holds units and runs none of them, `serves` false, it is kept
    /// out of the tunnel instead, [`Node::hold_tunnel`].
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

    /// Whether this node can serve what Cloudflare sends it: it holds no
    /// unit yet, so the proxy sends every request to other nodes' copies,
    /// or one of its units runs. None when Docker can't say.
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

    /// Takes this node out of the tunnel while it holds units and runs none
    /// of them, `serves` false, so Cloudflare sends their visitors to the
    /// other nodes' connectors, not to a proxy with nothing to serve them
    /// with; the connectors a proxy upgrade stopped are held with them.
    /// Puts it back once `serves` is true. Saves the state when it changes.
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

    /// Notes that Meridian now speaks to this node as `server`. When that
    /// is another server than before, this one deleted and joined again,
    /// Meridian has none of its reports: every unit is applied again, which
    /// keeps each container already made as asked, so its outcome and
    /// address are reported, and the proxy's listener is sent again. The
    /// caller saves the state.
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

    /// Starts again each unit's container the host or Docker stopped,
    /// [`revive::revive`]: its record says it is this node's still. Gives
    /// the keys of the `units` whose service runs a container of another
    /// version than the unit's, such as one an interrupted deploy left
    /// running or one started by hand: [`Self::due`] deploys those again,
    /// which keeps the right container and stops the others. Empty when the
    /// containers can't be listed: the next pass looks again.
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

    /// Whether `unit` needs applying: it is new or changed, its volume is
    /// to be made from the data of the node it moves off, it failed and is
    /// due for a retry, or it is among `off_version`, whose service runs
    /// another version than its own.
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

    /// A record for unit `key` that Meridian listed for removal but this
    /// node has none of, such as one whose state was lost, or whose first
    /// apply was cut short, so removing it takes any of its containers off
    /// the host and reports it removed, which Meridian waits for: with the
    /// deployment of its newest container, or 0 when none is left. None
    /// when its containers can't be looked for, and none for a service a
    /// `wanted` unit still runs, whose containers they are.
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

    /// Makes sure the units' network is on the server's subnet with the
    /// private DNS on it, [`Node::serve_network`], then the firewall,
    /// [`Node::guard`], which lets the DNS's questions in from that
    /// network's bridge. The firewall is applied even when the network
    /// fails, so the isolation rules stay current: only the DNS's rules
    /// wait, on the bridge last known. Units wait for both.
    async fn apply_network(&mut self, subnet: Option<&str>) -> Result<(), PassError> {
        let network = self.serve_network(subnet).await;
        self.guard().await?;
        network
    }

    /// Applies the firewall when the private DNS's bridge changed, and
    /// again every [`FIREWALL_REAPPLY`]. Applying it unchanged again only
    /// logs a failure: the rules still stand as they were. While the
    /// private DNS listens on the units' network's gateway, its questions
    /// come in from that network's bridge, which is named for it.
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

    /// Makes sure the units' network is on this node's `subnet`, made there
    /// before anything joins it, and the private DNS listens on its
    /// gateway; with no subnet, on a server that isn't a node, stops the
    /// private DNS. The private DNS that won't start is only logged, and
    /// tried again next pass.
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

    /// Deploys `unit`, one of the desired state's, and records how it went,
    /// with where it is served from then; `offline` is what was saved of
    /// that state. Fails only when the outcome can't be trusted: the node
    /// is stopping, or the state can't be saved.
    async fn apply(&mut self, unit: &Unit, offline: &Offline) -> Result<(), PassError> {
        let fingerprint = unit.fingerprint.clone();
        let Target { app, reference, .. } = Target::new(unit);
        let previous = self.state.units.get(&unit.key);
        // Whatever served it still does while the new version starts.
        let address = previous.and_then(|record| record.address.clone());
        // The image the last apply ran, such as a failed deployment's, which
        // nothing else would ever remove.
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

        // A unit moving here with its volume makes it from the old node's
        // data first.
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
        // Interrupted: the state stays as it was, so the next run applies
        // the unit again.
        self.check_cancelled()?;
        // Docker keeps it while a container uses it, such as the one still
        // serving when this deploy failed, or one kept for a rollback.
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

    /// The addresses on [`NETWORK`] of the running containers of each app
    /// on this host. None when Docker can't say, which is logged.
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

    /// With `serving`, what [`Node::serving`] found: reports each unit
    /// whose serving address changed since it was reported, with the
    /// status and error it was last reported with, failed ones too: the old
    /// container of a unit whose last deploy failed still serves. Then
    /// gives the private DNS every private name of `offline`'s units, by
    /// project, with this node's copies, and the other nodes' copies, and
    /// the project of each of this node's containers. Without `serving`,
    /// nothing changes. The caller saves the state.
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
        // Every unit's name, even one with no copy up here, in its project;
        // and the project of each of its containers, old ones a deploy
        // still holds too: the resolver answers a container only the names
        // of its own project.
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

    /// Takes a unit Meridian listed for removal off the host and forgets
    /// it. A failure is recorded and retried later, across restarts too. A
    /// unit whose app isn't a service's is only forgotten: its containers
    /// and the proxy route are someone else's, such as Meridian's own on a
    /// one-server install.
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
                // A failed deployment's image, which no removed container
                // took with it.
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

    /// [`Node::apply_routes`] with `offline`'s. A failure is only logged:
    /// the proxy keeps the routes it had, and the next pass tries again.
    async fn push_routes(&mut self, offline: &Offline) -> Result<(), PassError> {
        if let Err(err) = self.apply_routes(offline.mesh()).await {
            self.check_cancelled()?;
            tracing::warn!("routes: {}", report(&err));
        }
        Ok(())
    }

    /// Gives the proxy the mesh (the remote routes, the peers and the
    /// region) when it changed, and notes the proxy's peer listener for the
    /// next report. A node without a running proxy has nothing to give it
    /// to: its first deploy, or its tunnel connector, makes one.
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

/// Whether a unit may be tried now: it didn't fail, or long enough ago.
/// The keys of the `units` whose service has a running container among
/// `containers` of another version than the unit's image.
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

/// The running containers of each app on this host, as [`Node::serving`]
/// found them.
#[derive(Debug)]
struct Serving {
    /// The address of the container that serves each app: its newest
    /// running one.
    newest: HashMap<String, Ipv4Addr>,
    /// Every running container's address, by app.
    every: HashMap<String, Vec<Ipv4Addr>>,
}

impl Serving {
    /// The address of the container that serves `app`.
    fn get(&self, app: &str) -> Option<&Ipv4Addr> {
        self.newest.get(app)
    }
}
