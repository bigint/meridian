use std::collections::HashMap;
use std::net::Ipv4Addr;

use meridian_proto::container::{PROXY_LABEL, PROXY_NAME};
use meridian_proto::proxy::{INSTANCE_ENV, STOP_TIMEOUT as PROXY_STOP_TIMEOUT};
use meridian_proto::sha256_hex;

use super::{HOLDER_LABEL, HOLDER_STOP_TIMEOUT, NETWORK, Proxy};
use crate::docker::{Limits, Restart, Spec};

impl Proxy<'_> {
    // No published ports: only the tunnel and other nodes reach it.
    pub(super) fn spec(image: &str, holder: &str, instance: &str) -> Spec {
        Spec {
            image: image.to_owned(),
            entrypoint: Vec::new(),
            cmd: Vec::new(),
            env: vec![format!("{INSTANCE_ENV}={instance}")],
            // The agent tells the proxy apart by this label.
            labels: HashMap::from([(PROXY_LABEL.to_owned(), "1".to_owned())]),
            binds: PROXY_BINDS.map(str::to_owned).to_vec(),
            network: format!("container:{holder}"),
            address: None,
            aliases: Vec::new(),
            dns: Vec::new(),
            restart: Restart::UnlessStopped,
            cap_drop: Vec::new(),
            sysctls: HashMap::new(),
            stop_timeout: Some(PROXY_STOP_TIMEOUT),
            limits: Limits::default(),
            healthcheck: true,
        }
    }

    // The image is not in the hash: the holder never needs another.
    pub(super) fn holder_spec(image: &str, address: Option<Ipv4Addr>) -> Spec {
        let spec = Spec {
            image: image.to_owned(),
            entrypoint: Vec::new(),
            cmd: vec!["hold".to_owned()],
            env: Vec::new(),
            labels: HashMap::new(),
            binds: Vec::new(),
            network: NETWORK.to_owned(),
            address,
            aliases: vec![PROXY_NAME.to_owned()],
            dns: Vec::new(),
            restart: Restart::UnlessStopped,
            cap_drop: Vec::new(),
            sysctls: SYSCTLS
                .map(|(key, value)| (key.to_owned(), value.to_owned()))
                .into(),
            stop_timeout: Some(HOLDER_STOP_TIMEOUT),
            limits: Limits::default(),
            // The image's health check is the proxy's, which the holder doesn't run.
            healthcheck: false,
        };
        let made = format!(
            "{:?}",
            (
                &spec.cmd,
                &spec.network,
                spec.address,
                &spec.aliases,
                spec.restart,
                SYSCTLS
            )
        );
        let mut hash = sha256_hex(made.as_bytes());
        hash.truncate(32);
        Spec {
            labels: HashMap::from([(HOLDER_LABEL.to_owned(), hash)]),
            ..spec
        }
    }
}

/// The proxy's network, which it shares. Under load a pooled connection to a backend or another
/// node's proxy can idle out while new ones open, and each close holds its port in TIME_WAIT
/// for 60 s: without reuse the ports run out and every request to that backend fails.
const SYSCTLS: [(&str, &str); 1] = [("net.ipv4.tcp_tw_reuse", "1")];

const PROXY_BINDS: [&str; 2] = [
    "meridian_proxy_state:/var/lib/meridian-proxy",
    "meridian_proxy_run:/run/meridian-proxy",
];
