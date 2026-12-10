use std::collections::HashMap;
use std::net::Ipv4Addr;

use meridian_proto::container::{PROXY_LABEL, PROXY_NAME};
use meridian_proto::proxy::{INSTANCE_ENV, STOP_TIMEOUT as PROXY_STOP_TIMEOUT};
use meridian_proto::sha256_hex;

use super::{HOLDER_LABEL, HOLDER_STOP_TIMEOUT, NETWORK, Proxy};
use crate::node::docker::{Limits, Restart, Spec};

impl Proxy<'_> {
    // No published ports: only the tunnel and other nodes reach it.
    pub(super) fn spec(image: &str, holder: &str, instance: &str) -> Spec {
        Spec {
            image: image.to_owned(),
            entrypoint: Vec::new(),
            cmd: Vec::new(),
            env: vec![format!("{INSTANCE_ENV}={instance}")],
            labels: HashMap::from([(PROXY_LABEL.to_owned(), made())]),
            binds: PROXY_BINDS.map(str::to_owned).to_vec(),
            network: format!("container:{holder}"),
            address: None,
            aliases: Vec::new(),
            dns: Vec::new(),
            restart: Restart::UnlessStopped,
            cap_drop: Vec::new(),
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
                spec.restart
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

const PROXY_BINDS: [&str; 2] = [
    "meridian_proxy_state:/var/lib/meridian-proxy",
    "meridian_proxy_run:/run/meridian-proxy",
];

pub(super) fn made() -> String {
    let made = format!(
        "{:?}",
        (
            PROXY_BINDS,
            "holder",
            Restart::UnlessStopped,
            PROXY_STOP_TIMEOUT
        )
    );
    let mut hash = sha256_hex(made.as_bytes());
    hash.truncate(32);
    hash
}
