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

pub const SPEC_HASH_LABEL: &str = "meridian.spec.hash";
// Far more than any app needs, far fewer than it takes to starve the host.
const PIDS_LIMIT: i64 = 4096;
// Raw sockets would let an app forge ARP on the shared bridge and pose as the proxy or tunnel connector.
const CAP_DROP: [&str; 1] = ["NET_RAW"];

#[derive(Debug)]
pub struct Target<'a> {
    pub unit: &'a Unit,
    pub app: String,
    pub version: &'a str,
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

    pub fn container_name(&self) -> String {
        container::container_name(&self.app, self.version)
    }

    pub fn routed(&self) -> bool {
        !self.unit.domains.is_empty()
    }

    pub fn health_path(&self) -> Option<&str> {
        self.unit.health_path.as_deref()
    }

    pub fn health_timeout(&self) -> Duration {
        Duration::from_secs(self.unit.health_timeout.into())
    }

    pub fn limits_cpu(&self) -> bool {
        self.unit.cpu_millicores > 0
    }

    // Docker refuses a CPU limit above the host's CPUs, and one equal to them limits nothing.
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

    pub fn has_volume(&self) -> bool {
        self.unit.volume.is_some()
    }

    pub fn volume(&self) -> Option<String> {
        self.has_volume()
            .then(|| volume_name(self.unit.volume_id_or_service()))
    }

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
            // A start command replaces the image's entrypoint as well as its
            // command: an entrypoint such as Railpack's `bash -c` would run
            // only the first word of it.
            entrypoint: unit.command.clone(),
            cmd: Vec::new(),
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

// Secret values are included, so only the hash is kept.
fn spec_hash(spec: &Spec, unit: &Unit) -> String {
    #[derive(Serialize)]
    struct Identity<'a> {
        image: &'a str,
        // Left out when empty, so a unit without a start command keeps its hash.
        #[serde(skip_serializing_if = "<[String]>::is_empty")]
        entrypoint: &'a [String],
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
        entrypoint: &spec.entrypoint,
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
