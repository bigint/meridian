//! What a unit becomes on the host: its image reference, its container's
//! name and labels, how it is health-checked, and the container spec, its
//! limits included, with the hash that tells a later deploy whether
//! anything in it changed.

use std::collections::HashMap;
use std::net::IpAddr;
use std::time::Duration;
use uuid::Uuid;

use meridian_proto::container::{
    self, APP_LABEL, DEPLOYMENT_ID_LABEL, PROJECT_ID_LABEL, SERVICE_ID_LABEL, VERSION_LABEL,
};
use meridian_proto::node::{RestartPolicy, Unit, volume_name};
use meridian_proto::sha256_hex;
use serde::Serialize;

use crate::node::docker::{ImageRef, Limits, Restart, Spec};
use crate::node::proxy::NETWORK;

/// The label holding [`spec_hash`] of the spec a container was made from.
pub const SPEC_HASH_LABEL: &str = "meridian.spec.hash";
/// How many processes and threads a unit's container may have at once: far
/// more than any app needs, and far fewer than it takes to starve the host,
/// the proxy and the tunnel connector on it, of their own.
const PIDS_LIMIT: i64 = 4096;
/// Taken from every unit: with raw sockets an app could forge ARP and
/// addresses on the shared bridge, posing as the tunnel connector or the
/// proxy to the other.
const CAP_DROP: [&str; 1] = ["NET_RAW"];

/// How a unit's container is named, labelled and checked.
#[derive(Debug)]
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

    /// Whether the proxy routes the unit: it has domains. The proxy
    /// health-checks a new container of one before switching to it.
    pub fn routed(&self) -> bool {
        !self.unit.domains.is_empty()
    }

    /// The path the proxy's health check requests; none checks only that
    /// the container's port takes connections.
    pub fn health_path(&self) -> Option<&str> {
        self.unit.health_path.as_deref()
    }

    /// How long a new container has to pass its health check.
    pub fn health_timeout(&self) -> Duration {
        Duration::from_secs(self.unit.health_timeout.into())
    }

    /// Whether the unit limits its container's CPU, which takes the host's
    /// CPU count to apply: see [`Target::spec`].
    pub fn limits_cpu(&self) -> bool {
        self.unit.cpu_millicores > 0
    }

    /// What the container may use of the host: the unit's memory and CPU
    /// limits, when it sets them, and always [`PIDS_LIMIT`]. Docker refuses
    /// a CPU limit above the `host_cpus` it can run containers on, and one
    /// at them limits nothing, so on a node with no more CPUs than the limit
    /// the container may use them all; with `host_cpus` unknown the limit
    /// stands as set.
    fn limits(&self, host_cpus: Option<i64>) -> Limits {
        let unit = self.unit;
        Limits {
            memory: (unit.memory_mib > 0).then(|| i64::from(unit.memory_mib) << 20),
            nano_cpus: self
                .limits_cpu()
                .then(|| i64::from(unit.cpu_millicores) * 1_000_000)
                .filter(|&limit| {
                    host_cpus.is_none_or(|cpus| limit < cpus.saturating_mul(1_000_000_000))
                }),
            pids: Some(PIDS_LIMIT),
        }
    }

    /// Whether the unit keeps data in its service's volume: such a unit
    /// never runs two containers at once.
    pub fn has_volume(&self) -> bool {
        self.unit.volume.is_some()
    }

    /// The service's volume, [`volume_name`], when it has one.
    pub fn volume(&self) -> Option<String> {
        self.has_volume().then(|| volume_name(self.unit.service))
    }

    /// The new container's spec, its hash among the labels. `dns` is the
    /// node's private DNS, the only server the container asks for every
    /// name Docker's own resolver doesn't know; none keeps the host's
    /// resolvers. `host_cpus` is how many CPUs Docker can run containers
    /// on here, which only a unit that [`Target::limits_cpu`] needs.
    pub fn spec(&self, dns: Option<IpAddr>, host_cpus: Option<i64>) -> Spec {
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
                .zip(unit.volume.as_deref())
                .map(|(volume, path)| format!("{volume}:{path}"))
                .into_iter()
                .collect(),
            network: NETWORK.to_owned(),
            address: None,
            aliases: Vec::new(),
            dns: dns.into_iter().collect(),
            restart: match unit.restart.policy {
                RestartPolicy::No => Restart::No,
                RestartPolicy::Always => Restart::Always,
                RestartPolicy::OnFailure => Restart::OnFailure(unit.restart.max_retries),
            },
            cap_drop: CAP_DROP.map(str::to_owned).to_vec(),
            stop_timeout: None,
            limits: self.limits(host_cpus),
            healthcheck: true,
        };
        labels.insert(SPEC_HASH_LABEL.to_owned(), spec_hash(&spec, unit));
        Spec { labels, ..spec }
    }
}

/// The SHA-256, in hex, of everything that makes a container what it is:
/// image, command, environment (secret values included, so only the hash
/// is kept), volume, network, DNS servers, restart policy, dropped
/// capabilities, the limits as applied on this host, and the ids
/// telemetry files it under.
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
        memory: Option<i64>,
        nano_cpus: Option<i64>,
        pids: Option<i64>,
        project: Uuid,
        service: Uuid,
        deployment: Uuid,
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
        memory: spec.limits.memory,
        nano_cpus: spec.limits.nano_cpus,
        pids: spec.limits.pids,
        project: unit.project,
        service: unit.service,
        deployment: unit.deployment,
    };
    // Strings, integers and lists of strings always encode.
    sha256_hex(&serde_json::to_vec(&identity).unwrap_or_default())
}
