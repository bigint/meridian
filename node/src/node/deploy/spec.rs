//! What a unit becomes on the host: its image reference, its container's
//! name and labels, and the container spec with the hash that tells a
//! later deploy whether anything in it changed.

use std::collections::HashMap;
use std::fmt::Write as _;
use std::time::Duration;

use meridian_proto::container::{
    self, APP_LABEL, DEPLOYMENT_ID_LABEL, PROJECT_ID_LABEL, ROLE_LABEL, SERVICE_ID_LABEL,
};
use meridian_proto::node::{RestartPolicy, Unit};
use ring::digest::{SHA256, digest};
use serde::Serialize;

use crate::node::docker::{ImageRef, Restart, Spec};
use crate::node::proxy::NETWORK;

/// The role every unit's container runs as.
pub const ROLE: &str = "web";
/// The label holding the image tag a container was made from.
const VERSION_LABEL: &str = "meridian.version";
/// The label holding [`spec_hash`] of the spec a container was made from.
pub const SPEC_HASH_LABEL: &str = "meridian.spec.hash";
/// How long the proxy gives a new container to answer its health check.
pub const HEALTH_TIMEOUT: Duration = Duration::from_secs(30);
/// What the proxy checks when a unit with domains names no path: any answer
/// below 400 at the root counts as healthy.
const DEFAULT_HEALTH_PATH: &str = "/";

/// How a unit's container is named, labelled and checked.
#[derive(Debug, Clone)]
pub struct Target<'a> {
    pub unit: &'a Unit,
    /// `svc-<service>`: the containers' app, and the proxy's service prefix.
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

    /// `<app>-<role>-<version>`, which the agent reads the version back
    /// from.
    pub fn container_name(&self) -> String {
        container::container_name(&self.app, ROLE, self.version)
    }

    /// The proxy's service for the unit, `<app>-<role>`.
    pub fn service(&self) -> String {
        service(&self.app, ROLE)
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

    /// The new container's spec, its hash among the labels.
    pub fn spec(&self) -> Spec {
        let unit = self.unit;
        let mut labels = HashMap::from([
            (APP_LABEL.to_owned(), self.app.clone()),
            (ROLE_LABEL.to_owned(), ROLE.to_owned()),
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
            binds: Vec::new(),
            ports: Vec::new(),
            network: NETWORK.to_owned(),
            restart: match unit.restart.policy {
                RestartPolicy::No => Restart::No,
                RestartPolicy::Always => Restart::Always,
                RestartPolicy::OnFailure => Restart::OnFailure(unit.restart.max_retries),
            },
        };
        labels.insert(SPEC_HASH_LABEL.to_owned(), spec_hash(&spec, unit));
        Spec { labels, ..spec }
    }
}

/// The proxy's service for an app's role, `<app>-<role>`.
pub fn service(app: &str, role: &str) -> String {
    format!("{app}-{role}")
}

/// The SHA-256, in hex, of everything that makes a container what it is:
/// image, command, environment (secret values included, so only the hash
/// is kept), network, restart policy, and the ids telemetry files it under.
fn spec_hash(spec: &Spec, unit: &Unit) -> String {
    #[derive(Serialize)]
    struct Identity<'a> {
        image: &'a str,
        cmd: &'a [String],
        env: &'a [String],
        network: &'a str,
        restart: String,
        project: i64,
        service: i64,
        deployment: i64,
    }
    let identity = Identity {
        image: &spec.image,
        cmd: &spec.cmd,
        env: &spec.env,
        network: &spec.network,
        restart: format!("{:?}", spec.restart),
        project: unit.project,
        service: unit.service,
        deployment: unit.deployment,
    };
    // Strings, integers and lists of strings always encode.
    let bytes = serde_json::to_vec(&identity).unwrap_or_default();
    let mut out = String::with_capacity(64);
    for byte in digest(&SHA256, &bytes).as_ref() {
        // Writing to a String cannot fail.
        let _ = write!(out, "{byte:02x}");
    }
    out
}
