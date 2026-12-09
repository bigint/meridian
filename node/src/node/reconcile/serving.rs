use std::collections::hash_map::Entry;
use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use uuid::Uuid;

use meridian_proto::container::PROJECT_ID_LABEL;
use meridian_proto::runtime::report;

use std::sync::Arc;
use std::time::Duration;

use tokio_util::sync::CancellationToken;

use super::Node;
use crate::network::{Firewall, Isolation};
use crate::node::docker::{Engine, State as ContainerState, Summary};
use crate::node::proxy::{self, NETWORK};
use crate::node::state::Offline;

/// How often the firewall takes up who runs here, between passes too.
const WATCH_EVERY: Duration = Duration::from_secs(2);

/// Each running container's address, with its project.
fn members(containers: &[Summary]) -> BTreeMap<Ipv4Addr, Uuid> {
    containers
        .iter()
        .filter(|container| container.state == ContainerState::Running)
        .filter_map(|container| {
            let address = container.addresses.get(NETWORK)?.parse::<Ipv4Addr>().ok()?;
            // The node sets this label on every container it makes, over any the image carries.
            let project = container.labels.get(PROJECT_ID_LABEL)?.parse().ok()?;
            Some((address, project))
        })
        .collect()
}

/// Keeps the firewall's rules among containers current while a pass is busy with one unit, such
/// as when Docker restarts a container on another address, or another project's takes one up.
pub async fn watch(engine: Engine, firewall: Arc<Firewall>, shutdown: CancellationToken) {
    let mut every = tokio::time::interval(WATCH_EVERY);
    every.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Delay);
    loop {
        tokio::select! {
            () = shutdown.cancelled() => return,
            _ = every.tick() => {}
        }
        let Ok(containers) = engine
            .list_labelled(meridian_proto::container::APP_LABEL)
            .await
        else {
            continue;
        };
        if let Err(err) = firewall.relist(members(&containers)).await {
            tracing::warn!("keep the rules among containers current: {}", report(&err));
        }
    }
}

impl Node {
    pub(super) async fn serving(&self) -> Option<Serving> {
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
        let members = members(&containers);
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
            members,
        })
    }

    /// Who may reach whom among containers, from the containers running here and the last state
    /// Meridian gave; that state stays in force while Meridian is out of reach.
    pub(super) fn isolation(&self, serving: &Serving) -> Isolation {
        let offline = self.offline.as_deref();
        let subnet = offline.and_then(|offline| offline.subnet.clone());
        // Where the proxy is meant to be, and where it is if it was made before that was known.
        let meant = subnet.as_deref().and_then(proxy::address);
        let listens = self
            .state
            .proxy
            .as_deref()
            .and_then(|listener| listener.parse::<SocketAddr>().ok())
            .and_then(|listener| v4(listener.ip()));
        let remote = offline
            .into_iter()
            .flat_map(|offline| &offline.internal)
            .map(|(&project, names)| {
                let addresses: BTreeSet<Ipv4Addr> =
                    names.values().flatten().copied().filter_map(v4).collect();
                (project, addresses)
            })
            .collect();
        let peers = offline
            .into_iter()
            .flat_map(|offline| &offline.proxy_peers)
            .copied()
            .filter_map(v4)
            .collect();
        let servers = offline
            .into_iter()
            .flat_map(|offline| &offline.servers)
            .copied()
            .filter_map(v4)
            .collect();
        let others = offline
            .into_iter()
            .flat_map(|offline| offline.subnets.iter().cloned())
            .collect();
        Isolation {
            subnet,
            others,
            interface: self.private_interface.clone(),
            servers,
            proxies: meant.into_iter().chain(listens).collect(),
            peers,
            local: serving.members.clone(),
            remote,
        }
    }

    // Failed units are reported too: the old container still serves.
    pub(super) async fn refresh(&mut self, offline: &Offline, serving: Option<&Serving>) {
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

        // Before the resolver: a name it newly answers is then already reachable.
        if let Err(err) = self.firewall.isolate(&self.isolation(serving)).await {
            tracing::warn!("firewall: {}", report(&err));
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
}

#[derive(Debug)]
pub(super) struct Serving {
    newest: HashMap<String, Ipv4Addr>,
    every: HashMap<String, Vec<Ipv4Addr>>,
    /// Every running container's address, with its project.
    members: BTreeMap<Ipv4Addr, Uuid>,
}

fn v4(address: IpAddr) -> Option<Ipv4Addr> {
    match address {
        IpAddr::V4(address) => Some(address),
        IpAddr::V6(_) => None,
    }
}

impl Serving {
    pub(super) fn get(&self, app: &str) -> Option<&Ipv4Addr> {
        self.newest.get(app)
    }
}
