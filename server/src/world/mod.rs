//! A copy of the rows desired state reads, and the [`Targets`] built from them, so desired state
//! is built from memory, not Postgres. Triggers note every change to those rows in `changes`; [`feed`]
//! takes them in order and reloads only the keys they name.

mod feed;
mod load;

use std::collections::{HashMap, HashSet};
use std::sync::{Arc, PoisonError, RwLock};

use meridian_proto::node::UnitStatus;
use time::OffsetDateTime;
use tokio::sync::watch;
use uuid::Uuid;

use crate::cloudflare;
use crate::deployments::Deployment;
use crate::placement::{Fleet, Placed, Targets};
use crate::servers::Server;
use crate::service::{self, Named, Sealed};
use crate::store::Store;

pub use self::feed::{listen, spawn};

#[derive(Clone, Debug)]
pub struct World {
    /// The last change taken; replicas that took the same changes have the same version.
    pub version: i64,
    pub targets: Arc<Targets>,
    /// The edges that run the tunnel's connector, picked by [`cloudflare::connectors`] with the targets.
    connectors: Arc<HashSet<Uuid>>,
    /// Every server not deleted; the live nodes among them are the fleet's.
    servers: Arc<HashMap<Uuid, Server>>,
    services: Arc<HashMap<Uuid, Arc<Service>>>,
    /// By server, in unit key order.
    reported: Arc<HashMap<Uuid, Arc<Vec<Reported>>>>,
    /// Volumes removed, or whose service was deleted, by volume id.
    dropped: Arc<HashMap<Uuid, Dropped>>,
    /// The tunnel's token, still sealed.
    tunnel: Option<Vec<u8>>,
}

/// What a node's unit needs of its service.
#[derive(Debug)]
pub struct Service {
    pub named: Named,
    /// The deployment that runs, or is going out.
    pub current: Option<Deployment>,
    /// The first is its public one.
    pub domains: Vec<String>,
    pub credentials: Option<Sealed>,
    placed: Placed,
    pins: Vec<Uuid>,
}

/// A volume nodes delete once nothing mounts it.
#[derive(Clone, Copy, Debug)]
pub struct Dropped {
    pub service: Uuid,
    pub at: OffsetDateTime,
}

/// A unit as its node last reported it.
#[derive(Debug, sqlx::FromRow)]
pub struct Reported {
    pub server_id: Uuid,
    pub unit_key: String,
    #[sqlx(try_from = "String")]
    pub status: UnitStatus,
    pub address: Option<String>,
}

impl World {
    pub fn server(&self, id: Uuid) -> Option<&Server> {
        self.servers.get(&id)
    }

    /// Every server not deleted, in no order.
    pub fn servers(&self) -> impl Iterator<Item = &Server> {
        self.servers.values()
    }

    pub fn service(&self, id: Uuid) -> Option<&Service> {
        self.services.get(&id).map(AsRef::as_ref)
    }

    pub fn reported(&self, server: Uuid) -> &[Reported] {
        self.reported
            .get(&server)
            .map_or(&[], |units| units.as_slice())
    }

    /// Volumes nodes still drop, in id order.
    pub fn dropped(&self, now: OffsetDateTime) -> Vec<Uuid> {
        let since = now.saturating_sub(service::DROP_VOLUMES_FOR);
        let mut out: Vec<Uuid> = self
            .dropped
            .iter()
            .filter(|(_, d)| d.at >= since)
            .map(|(id, _)| *id)
            .collect();
        out.sort_unstable();
        out
    }

    pub fn runs_connector(&self, server: Uuid) -> bool {
        self.connectors.contains(&server)
    }

    /// The tunnel's token, still sealed.
    pub fn tunnel(&self) -> Option<&[u8]> {
        self.tunnel.as_deref()
    }
}

fn connectors(targets: &Targets) -> HashSet<Uuid> {
    cloudflare::connectors(&targets.fleet.nodes)
        .into_iter()
        .collect()
}

fn targets(servers: &HashMap<Uuid, Server>, services: &HashMap<Uuid, Arc<Service>>) -> Targets {
    let mut nodes: Vec<Server> = servers
        .values()
        .filter(|s| s.is_live_node())
        .cloned()
        .collect();
    nodes.sort_unstable_by_key(|node| node.id);
    let pins = services
        .values()
        .flat_map(|svc| svc.pins.iter().map(|node| (svc.named.id, *node)));
    Targets::new(
        Fleet::new(nodes, pins),
        services.values().map(|svc| &svc.placed),
    )
}

/// The world each reader takes as it is now; the feed swaps in the next.
#[derive(Clone, Debug)]
pub struct Worlds {
    now: Arc<RwLock<Arc<World>>>,
    /// Moves with every new world and every [`Worlds::nudge`].
    moved: Arc<watch::Sender<u64>>,
}

impl Worlds {
    pub async fn load(store: &Store) -> Result<Self, sqlx::Error> {
        let world = World::load(store).await?;
        Ok(Self {
            now: Arc::new(RwLock::new(Arc::new(world))),
            moved: Arc::new(watch::Sender::new(0)),
        })
    }

    pub fn now(&self) -> Arc<World> {
        // A world is swapped whole, so one left by a panic is still whole.
        self.now
            .read()
            .unwrap_or_else(PoisonError::into_inner)
            .clone()
    }

    /// Wakes when desired state may have moved.
    pub fn watch(&self) -> watch::Receiver<u64> {
        self.moved.subscribe()
    }

    /// Desired state also reads liveness and volume uploads, which live outside the world.
    pub fn nudge(&self) {
        self.moved.send_modify(|n| *n = n.wrapping_add(1));
    }

    fn set(&self, world: World) {
        *self.now.write().unwrap_or_else(PoisonError::into_inner) = Arc::new(world);
        self.nudge();
    }
}
