//! A copy of the rows desired state reads, and the [`Targets`] built from them, so a node's poll
//! reads memory, not Postgres. Triggers note every change to those rows in `changes`; [`feed`]
//! takes them in order and reloads only the keys they name.

mod feed;
mod load;

use std::collections::HashMap;
use std::sync::{Arc, PoisonError, RwLock};

use meridian_proto::node::UnitStatus;
use time::OffsetDateTime;
use uuid::Uuid;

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
    services: Arc<HashMap<Uuid, Arc<Service>>>,
    /// By server, in unit key order.
    reported: Arc<HashMap<Uuid, Arc<Vec<Reported>>>>,
    /// Services deleted with a volume, and when.
    deleted: Arc<HashMap<Uuid, OffsetDateTime>>,
    tunnel: Option<Arc<Vec<u8>>>,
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
    pub fn service(&self, id: Uuid) -> Option<&Service> {
        self.services.get(&id).map(AsRef::as_ref)
    }

    pub fn reported(&self, server: Uuid) -> &[Reported] {
        self.reported
            .get(&server)
            .map_or(&[], |units| units.as_slice())
    }

    /// Services whose volumes nodes still drop, in id order.
    pub fn dropped(&self, now: OffsetDateTime) -> Vec<Uuid> {
        let since = now.saturating_sub(service::DROP_VOLUMES_FOR);
        let mut out: Vec<Uuid> = self
            .deleted
            .iter()
            .filter(|(_, at)| **at >= since)
            .map(|(id, _)| *id)
            .collect();
        out.sort_unstable();
        out
    }

    /// The tunnel's token, still sealed.
    pub fn tunnel(&self) -> Option<&[u8]> {
        self.tunnel.as_deref().map(Vec::as_slice)
    }
}

fn targets(nodes: Vec<Server>, services: &HashMap<Uuid, Arc<Service>>) -> Targets {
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
pub struct Worlds(Arc<RwLock<Arc<World>>>);

impl Worlds {
    pub async fn load(store: &Store) -> Result<Self, sqlx::Error> {
        let world = World::load(store).await?;
        Ok(Self(Arc::new(RwLock::new(Arc::new(world)))))
    }

    pub fn now(&self) -> Arc<World> {
        // A world is swapped whole, so one left by a panic is still whole.
        self.0
            .read()
            .unwrap_or_else(PoisonError::into_inner)
            .clone()
    }

    fn set(&self, world: World) {
        *self.0.write().unwrap_or_else(PoisonError::into_inner) = Arc::new(world);
    }
}
