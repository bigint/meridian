//! What a unit becomes on the host: its image reference, its container's
//! name and labels, and the container spec with the hash that tells a
//! later deploy whether anything in it changed.

use std::collections::HashMap;
use std::net::IpAddr;
use std::time::Duration;

use meridian_proto::container::{
    self, APP_LABEL, DEPLOYMENT_ID_LABEL, PROJECT_ID_LABEL, SERVICE_ID_LABEL, VERSION_LABEL,
};
use meridian_proto::node::{RestartPolicy, Unit, volume_name};
use meridian_proto::sha256_hex;
use serde::Serialize;

use crate::node::docker::{ImageRef, Restart, Spec};
use crate::node::proxy::NETWORK;

/// The resolver a container asks when the node's private DNS doesn't
/// answer, while meridian-node restarts: Docker's resolver tries the next
/// server only on a failure, never on a name that doesn't exist, so public
/// names keep resolving and private ones simply wait for the node.
const FALLBACK_DNS: IpAddr = IpAddr::V4(std::net::Ipv4Addr::new(1, 1, 1, 1));

/// The label holding [`spec_hash`] of the spec a container was made from.
pub const SPEC_HASH_LABEL: &str = "meridian.spec.hash";
/// How long the proxy gives a new container to answer its health check.
pub const HEALTH_TIMEOUT: Duration = Duration::from_secs(30);
/// What the proxy checks when a unit with domains names no path: any answer
/// below 400 at the root counts as healthy.
const DEFAULT_HEALTH_PATH: &str = "/";
/// Taken from every unit: with raw sockets an app could forge ARP and
/// addresses on the shared bridge, posing as the tunnel connector or the
/// proxy to the other.
const CAP_DROP: [&str; 1] = ["NET_RAW"];

/// How a unit's container is named, labelled and checked.
#[derive(Debug, Clone)]
pub struct Target<'a> {
    pub unit: &'a Unit,
    /// `svc-<service>`: the containers' app, and the proxy's service.
    pub app: String,
    /// The image tag, which names the container.
    pub version: &'a str,
    /// What is pulled and run.
    pub reference: String,
}

impl<'a> Target<'a> {
    pub fn new(unit: &'a Unit) -> Self {
        let image = ImageRef::parse(&unit.image);
        Self {
            unit,
            app: container::app_name(unit.service),
            version: image.tag,
            reference: image.pinned(),
        }
    }

    /// `<app>-<version>`.
    pub fn container_name(&self) -> String {
        container::container_name(&self.app, self.version)
    }

    /// The path the proxy checks before switching; none for a unit without
    /// domains, which the proxy doesn't route.
    pub fn health_path(&self) -> Option<&str> {
        if self.unit.domains.is_empty() {
            return None;
        }
        Some(if self.unit.health_path.is_empty() {
            DEFAULT_HEALTH_PATH
        } else {
            &self.unit.health_path
        })
    }

    /// Whether the unit keeps data in its service's volume: such a unit
    /// never runs two containers at once.
    pub fn has_volume(&self) -> bool {
        !self.unit.volume.is_empty()
    }

    /// The service's volume, [`volume_name`], when it has one.
    pub fn volume(&self) -> Option<String> {
        self.has_volume().then(|| volume_name(self.unit.service))
    }

    /// The new container's spec, its hash among the labels. `dns` is the
    /// node's private DNS, which the container asks for every name Docker's
    /// own resolver doesn't know, with [`FALLBACK_DNS`] after it; none keeps
    /// the host's resolvers.
    pub fn spec(&self, dns: Option<IpAddr>) -> Spec {
        let unit = self.unit;
        let mut labels = HashMap::from([
            (APP_LABEL.to_owned(), self.app.clone()),
            (VERSION_LABEL.to_owned(), self.version.to_owned()),
            (PROJECT_ID_LABEL.to_owned(), unit.project.to_string()),
            (SERVICE_ID_LABEL.to_owned(), unit.service.to_string()),
            (DEPLOYMENT_ID_LABEL.to_owned(), unit.deployment.to_string()),
        ]);
        let spec = Spec {
            image: self.reference.clone(),
            cmd: unit.command.clone(),
            // A BTreeMap keeps the variables sorted.
            env: unit
                .env
                .iter()
                .map(|(key, value)| format!("{key}={value}"))
                .collect(),
            labels: HashMap::new(),
            binds: self
                .volume()
                .map(|volume| format!("{volume}:{}", unit.volume))
                .into_iter()
                .collect(),
            ports: Vec::new(),
            network: NETWORK.to_owned(),
            dns: dns.into_iter().chain(dns.map(|_| FALLBACK_DNS)).collect(),
            restart: match unit.restart.policy {
                RestartPolicy::No => Restart::No,
                RestartPolicy::Always => Restart::Always,
                RestartPolicy::OnFailure => Restart::OnFailure(unit.restart.max_retries),
            },
            cap_drop: CAP_DROP.map(str::to_owned).to_vec(),
            stop_timeout: None,
        };
        labels.insert(SPEC_HASH_LABEL.to_owned(), spec_hash(&spec, unit));
        Spec { labels, ..spec }
    }
}

/// The SHA-256, in hex, of everything that makes a container what it is:
/// image, command, environment (secret values included, so only the hash
/// is kept), volume, network, DNS servers, restart policy, dropped
/// capabilities, and the ids telemetry files it under.
fn spec_hash(spec: &Spec, unit: &Unit) -> String {
    #[derive(Serialize)]
    struct Identity<'a> {
        image: &'a str,
        cmd: &'a [String],
        env: &'a [String],
        binds: &'a [String],
        network: &'a str,
        dns: Vec<String>,
        restart: String,
        cap_drop: &'a [String],
        project: i64,
        service: i64,
        deployment: i64,
    }
    let identity = Identity {
        image: &spec.image,
        cmd: &spec.cmd,
        env: &spec.env,
        binds: &spec.binds,
        network: &spec.network,
        dns: spec.dns.iter().map(ToString::to_string).collect(),
        restart: format!("{:?}", spec.restart),
        cap_drop: &spec.cap_drop,
        project: unit.project,
        service: unit.service,
        deployment: unit.deployment,
    };
    // Strings, integers and lists of strings always encode.
    sha256_hex(&serde_json::to_vec(&identity).unwrap_or_default())
}
