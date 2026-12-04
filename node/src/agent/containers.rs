//! Which containers are Meridian's, and the ids they carry in their labels.

use std::collections::HashMap;
use std::fs;

use meridian_proto::agent::snapshot::ContainerKind;
use meridian_proto::agent::telemetry::Ids;
use meridian_proto::container::{
    APP_LABEL, DEPLOYMENT_ID_LABEL, PROJECT_ID_LABEL, PROXY_NAME, ROLE_LABEL, SERVICE_ID_LABEL,
    service_of_app,
};

/// What a container's name and labels say it is to Meridian.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Class {
    pub kind: ContainerKind,
    /// Its `service` label; empty for the proxy.
    pub service: String,
    /// Its `role` label; empty for the proxy.
    pub role: String,
    /// What its name has after `<service>-<role>-`.
    pub version: String,
}

/// Whether a container is Meridian's. An app carries `service` and `role`
/// labels and is named `<service>-<role>-<version>`, the way meridian-node names it;
/// the proxy is recognised by its name. Nothing else is Meridian's.
pub fn classify(name: &str, labels: &HashMap<String, String>) -> Option<Class> {
    let label = |key: &str| labels.get(key).map_or("", String::as_str);
    let (service, role) = (label(APP_LABEL), label(ROLE_LABEL));
    if !service.is_empty() && !role.is_empty() {
        let version = name
            .strip_prefix(&format!("{service}-{role}-"))
            .unwrap_or_default();
        return Some(Class {
            kind: ContainerKind::App,
            service: service.to_owned(),
            role: role.to_owned(),
            version: version.to_owned(),
        });
    }
    (name == PROXY_NAME).then(|| Class {
        kind: ContainerKind::Proxy,
        service: service.to_owned(),
        role: role.to_owned(),
        version: String::new(),
    })
}

/// The Meridian ids in a container's labels. Containers from before meridian-node set
/// them carry only `service=svc-<id>`: then project and deployment are 0.
pub fn label_ids(labels: &HashMap<String, String>) -> Ids {
    let id = |key: &str| {
        labels
            .get(key)
            .and_then(|value| value.trim().parse::<i64>().ok())
            .filter(|id| *id >= 0)
            .unwrap_or_default()
    };
    let mut ids = Ids {
        project: id(PROJECT_ID_LABEL),
        service: id(SERVICE_ID_LABEL),
        deployment: id(DEPLOYMENT_ID_LABEL),
    };
    if ids.service == 0 {
        ids.service = labels
            .get(APP_LABEL)
            .and_then(|app| service_of_app(app))
            .unwrap_or_default();
    }
    ids
}

/// A full container id: 64 lowercase hex digits.
pub fn is_container_id(id: &str) -> bool {
    id.len() == 64 && is_hex(id)
}

pub fn is_hex(s: &str) -> bool {
    s.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
}

/// A container id as the docker CLI shows it, for log lines.
pub fn short(id: &str) -> &str {
    id.get(..12).unwrap_or(id)
}

/// The id of the container the agent runs in, never to be tailed: the full
/// id when the mounts show it (Docker bind-mounts `hostname`, `hosts` and
/// `resolv.conf` from `/var/lib/docker/containers/<id>/`), else the 12
/// digits of Docker's default hostname. None when neither says.
pub fn own_container_id() -> Option<String> {
    let from_mounts = fs::read_to_string("/proc/self/mountinfo")
        .ok()
        .and_then(|mounts| mounts.lines().find_map(mounted_id).map(str::to_owned));
    from_mounts.or_else(|| {
        fs::read_to_string("/proc/sys/kernel/hostname")
            .ok()
            .map(|name| name.trim().to_owned())
            .filter(|name| name.len() == 12 && is_hex(name))
    })
}

/// The container id in a mountinfo line that mounts one of Docker's
/// per-container files on `/etc/`.
fn mounted_id(line: &str) -> Option<&str> {
    line.match_indices("/containers/").find_map(|(at, marker)| {
        let rest = &line[at + marker.len()..];
        let id = rest.get(..64).filter(|id| is_hex(id))?;
        let file = rest[64..].strip_prefix('/')?;
        ["hostname ", "hosts ", "resolv.conf "]
            .iter()
            .find_map(|name| file.strip_prefix(name))
            .filter(|mount| mount.starts_with("/etc/"))
            .map(|_| id)
    })
}
