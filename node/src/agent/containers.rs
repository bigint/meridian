//! Which containers are Meridian's, and the ids they carry in their labels.

use std::collections::HashMap;
use uuid::Uuid;

use meridian_proto::agent::snapshot::ContainerKind;
use meridian_proto::agent::telemetry::Ids;
use meridian_proto::container::{
    APP_LABEL, DEPLOYMENT_ID_LABEL, PROJECT_ID_LABEL, PROXY_NAME, SERVICE_ID_LABEL, VERSION_LABEL,
    service_of_app,
};

/// What a container's name and labels say it is to Meridian.
#[derive(Debug)]
pub struct Class {
    pub kind: ContainerKind,
    /// Its `service` label; empty for the proxy.
    pub service: String,
    /// Its `meridian.version` label, which a container renamed out of a
    /// new one's way still carries; empty for the proxy.
    pub version: String,
}

/// Whether a container is Meridian's. An app carries a `service` label
/// naming a service's app, `svc-<id>`, the way meridian-node labels it; the
/// proxy is recognised by its name. Nothing else is Meridian's.
pub fn classify(name: &str, labels: &HashMap<String, String>) -> Option<Class> {
    let label = |key: &str| labels.get(key).map_or("", String::as_str);
    let service = label(APP_LABEL);
    if service_of_app(service).is_some() {
        return Some(Class {
            kind: ContainerKind::App,
            service: service.to_owned(),
            version: label(VERSION_LABEL).to_owned(),
        });
    }
    (name == PROXY_NAME).then(|| Class {
        kind: ContainerKind::Proxy,
        service: String::new(),
        version: String::new(),
    })
}

/// The Meridian ids in a container's labels; nil for one it doesn't carry.
pub fn label_ids(labels: &HashMap<String, String>) -> Ids {
    let id = |key: &str| {
        labels
            .get(key)
            .and_then(|value| value.trim().parse::<Uuid>().ok())
            .unwrap_or_default()
    };
    Ids {
        project: id(PROJECT_ID_LABEL),
        service: id(SERVICE_ID_LABEL),
        deployment: id(DEPLOYMENT_ID_LABEL),
    }
}

/// A full container id: 64 lowercase hex digits.
pub fn is_container_id(id: &str) -> bool {
    id.len() == 64 && is_hex(id)
}

pub fn is_hex(s: &str) -> bool {
    s.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
}

pub use crate::docker::short;
