use std::collections::hash_map::Entry;
use std::collections::{BTreeMap, HashMap};
use std::net::Ipv4Addr;
use uuid::Uuid;

use meridian_proto::runtime::report;

use super::Node;
use crate::node::docker::State as ContainerState;
use crate::node::proxy::NETWORK;
use crate::node::state::Offline;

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
}

impl Serving {
    pub(super) fn get(&self, app: &str) -> Option<&Ipv4Addr> {
        self.newest.get(app)
    }
}
