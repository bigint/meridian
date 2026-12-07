// Steps run in dependency order; while Meridian is unreachable the node keeps serving its last saved state.

mod apply;
mod keep;
mod network;
mod serving;
mod units;

use std::collections::{BTreeSet, HashMap};
use std::net::Ipv4Addr;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;
use uuid::Uuid;

use meridian_proto::node::{self, Desired, Unit};
use meridian_proto::proxy::client::ControlClient;
use meridian_proto::proxy::{Mesh, SOCKET};
use meridian_proto::runtime::report;
use tokio_util::sync::CancellationToken;

use super::api::{DesiredError, NodeApi};
use super::dns::Dns;
use super::docker::{DockerError, Engine};
use super::proxy::{self, NETWORK, Proxy, ProxyError};
use super::state::{self, Lock, Offline, State, StateError, Store};
use super::sweep;
use super::{Config, NodeError, STATE_PATH, user_agent};
use crate::meridian::Meridian;
use crate::network::{Firewall, NetworkError};

const REQUEST_TIMEOUT: Duration = Duration::from_secs(30);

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

#[derive(Debug)]
struct Fetched {
    fresh: bool,
    proxy_moved: bool,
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

    pub async fn pass(&mut self) -> Result<(), PassError> {
        self.reports_held = false;
        self.flush().await?;

        let Fetched { fresh, proxy_moved } = self.fetch().await?;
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
        self.remove_unwanted(&desired, &units, fresh).await?;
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

    async fn fetch(&mut self) -> Result<Fetched, PassError> {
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
        Ok(Fetched { fresh, proxy_moved })
    }

    pub(super) fn check_cancelled(&self) -> Result<(), PassError> {
        if self.shutdown.is_cancelled() {
            return Err(PassError::Cancelled);
        }
        Ok(())
    }
}
