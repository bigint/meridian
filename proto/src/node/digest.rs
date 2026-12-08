use super::{Desired, Unit};
use crate::sha256_hex;

impl Unit {
    /// `volume_from` is left out; map keys are sorted so env order can't change it.
    pub fn compute_fingerprint(&self) -> String {
        let unit = Self {
            fingerprint: String::new(),
            volume_from: None,
            ..self.clone()
        };
        sha256_hex(&encode(&unit))
    }
}

impl Desired {
    /// Sorted, tagged, NUL- and newline-separated entries, so no two inputs collide.
    pub fn compute_revision(&self) -> String {
        let mut units: Vec<&Unit> = self.units.iter().collect();
        units.sort_by(|a, b| a.key.cmp(&b.key));
        let mut removes: Vec<&str> = self.remove.iter().map(String::as_str).collect();
        removes.sort_unstable();

        let mut input = Vec::with_capacity(256);
        push_line(&mut input, &["server", &self.server.to_string()]);
        // An empty subnet line for none keeps the revisions nodes hold.
        push_line(
            &mut input,
            &["subnet", self.subnet.as_deref().unwrap_or("")],
        );
        if let Some(tunnel) = &self.tunnel {
            push_line(
                &mut input,
                &["tunnel", &sha256_hex(tunnel.token.as_bytes())],
            );
        }
        // A BTreeMap holds its hosts sorted.
        for (host, addrs) in &self.routes {
            push_line(&mut input, &["route", host, &addrs.join(",")]);
        }
        for peer in &self.proxy_peers {
            push_line(&mut input, &["proxy_peer", &peer.to_string()]);
        }
        if let Some(region) = &self.region {
            push_line(&mut input, &["region", region]);
        }
        for (project, names) in &self.internal {
            let project = project.to_string();
            for (name, addrs) in names {
                let addrs: Vec<String> = addrs.iter().map(ToString::to_string).collect();
                push_line(&mut input, &["internal", &project, name, &addrs.join(",")]);
            }
        }
        // No line without one, so a server outside the mesh keeps its revision.
        if let Some(wg) = &self.wireguard {
            let address = wg.address.map_or_default(|a| a.to_string());
            push_line(&mut input, &["wg_address", &address]);
            for peer in &wg.peers {
                push_line(
                    &mut input,
                    &[
                        "wg_peer",
                        &peer.key,
                        peer.endpoint.as_deref().unwrap_or(""),
                        &peer.allowed.join(","),
                    ],
                );
            }
        }
        for unit in units {
            push_line(&mut input, &["unit", &unit.key, &unit.fingerprint]);
            if let Some(from) = unit.volume_from {
                push_line(&mut input, &["volume_from", &unit.key, &from.to_string()]);
            }
        }
        for key in removes {
            push_line(&mut input, &["remove", key]);
        }
        let mut drops = self.drop_volumes.clone();
        drops.sort_unstable();
        for service in drops {
            push_line(&mut input, &["drop_volume", &service.to_string()]);
        }
        let mut exports: Vec<&super::Export> = self.exports.iter().collect();
        exports.sort_by_key(|export| export.service);
        for export in exports {
            push_line(
                &mut input,
                &[
                    "export",
                    &export.service.to_string(),
                    &export.deployment.to_string(),
                    if export.upload { "upload" } else { "" },
                ],
            );
        }
        sha256_hex(&input)
    }
}

/// Map keys sorted; it only holds strings, ints, and lists or maps of them, which always encode.
fn encode<T: serde::Serialize>(value: &T) -> Vec<u8> {
    serde_json::to_vec(value).unwrap_or_default()
}

fn push_line(input: &mut Vec<u8>, fields: &[&str]) {
    for (i, field) in fields.iter().enumerate() {
        if i > 0 {
            input.push(0);
        }
        input.extend_from_slice(field.as_bytes());
    }
    input.push(b'\n');
}
