//! A node's one socket to Meridian. The node says which desired state it holds; Meridian sends
//! the whole state when that isn't the current one, then only what changes.

use std::collections::BTreeMap;
use std::net::IpAddr;
use std::time::Duration;
use uuid::Uuid;

use serde::{Deserialize, Serialize};

use super::{Desired, Export, Tunnel, Unit};

pub const CONTROL_PATH: &str = "/agent/control";
pub const CONTROL_PROTOCOL: &str = "meridian.control.v1";
pub const MAX_CONTROL_BYTES: usize = 8 << 20;

/// Meridian pings this often; each side gives up on the other after [`SILENT_FOR`].
pub const PING_EVERY: Duration = Duration::from_secs(5);
pub const SILENT_FOR: Duration = Duration::from_secs(30);

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum NodeMessage {
    /// The revision the node holds; none asks for the whole state.
    Have { revision: Option<String> },
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum ControlMessage {
    Desired(Box<Desired>),
    Change(Box<Change>),
}

/// What turns the state at `from` into the one at `revision`.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Change {
    pub from: String,
    pub revision: String,
    /// New or changed, whole.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub units: Vec<Unit>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub units_gone: Vec<String>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub routes: BTreeMap<String, Vec<String>>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub routes_gone: Vec<String>,
    /// Everything else, whole, when any of it moved.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub rest: Option<Box<Rest>>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Rest {
    pub server: Uuid,
    pub subnet: Option<String>,
    pub tunnel: Option<Tunnel>,
    pub proxy_peers: Vec<IpAddr>,
    pub region: Option<String>,
    pub internal: BTreeMap<Uuid, BTreeMap<String, Vec<IpAddr>>>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub servers: Vec<IpAddr>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub subnets: Vec<String>,
    pub remove: Vec<String>,
    pub drop_volumes: Vec<Uuid>,
    pub exports: Vec<Export>,
}

impl Desired {
    fn rest(&self) -> Rest {
        Rest {
            server: self.server,
            subnet: self.subnet.clone(),
            tunnel: self.tunnel.clone(),
            proxy_peers: self.proxy_peers.clone(),
            region: self.region.clone(),
            internal: self.internal.clone(),
            servers: self.servers.clone(),
            subnets: self.subnets.clone(),
            remove: self.remove.clone(),
            drop_volumes: self.drop_volumes.clone(),
            exports: self.exports.clone(),
        }
    }

    /// What turns `old` into this.
    pub fn change_from(&self, old: &Self) -> Change {
        let before: BTreeMap<&str, &Unit> = old.units.iter().map(|u| (u.key.as_str(), u)).collect();
        let now: BTreeMap<&str, &Unit> = self.units.iter().map(|u| (u.key.as_str(), u)).collect();
        let rest = self.rest();
        Change {
            from: old.revision.clone(),
            revision: self.revision.clone(),
            units: now
                .iter()
                .filter(|(key, unit)| before.get(*key) != Some(*unit))
                .map(|(_, unit)| (*unit).clone())
                .collect(),
            units_gone: before
                .keys()
                .filter(|key| !now.contains_key(*key))
                .map(|key| (*key).to_owned())
                .collect(),
            routes: self
                .routes
                .iter()
                .filter(|(host, to)| old.routes.get(*host) != Some(*to))
                .map(|(host, to)| (host.clone(), to.clone()))
                .collect(),
            routes_gone: old
                .routes
                .keys()
                .filter(|host| !self.routes.contains_key(*host))
                .cloned()
                .collect(),
            rest: (rest != old.rest()).then(|| Box::new(rest)),
        }
    }

    /// This state with the change made, if the change starts here and ends where it says.
    pub fn changed(&self, change: Change) -> Option<Self> {
        if change.from != self.revision {
            return None;
        }
        let mut units: BTreeMap<String, Unit> = self
            .units
            .iter()
            .map(|u| (u.key.clone(), u.clone()))
            .collect();
        for key in &change.units_gone {
            units.remove(key);
        }
        for unit in change.units {
            units.insert(unit.key.clone(), unit);
        }
        let mut routes = self.routes.clone();
        for host in &change.routes_gone {
            routes.remove(host);
        }
        routes.extend(change.routes);
        let rest = change.rest.map_or_else(|| self.rest(), |rest| *rest);
        let mut next = Self {
            revision: String::new(),
            server: rest.server,
            subnet: rest.subnet,
            tunnel: rest.tunnel,
            routes,
            proxy_peers: rest.proxy_peers,
            region: rest.region,
            internal: rest.internal,
            servers: rest.servers,
            subnets: rest.subnets,
            units: units.into_values().collect(),
            remove: rest.remove,
            drop_volumes: rest.drop_volumes,
            exports: rest.exports,
        };
        next.revision = next.compute_revision();
        (next.revision == change.revision).then_some(next)
    }
}
