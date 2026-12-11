use std::collections::HashSet;
use std::net::{IpAddr, SocketAddr};

use meridian_proto::node::{Connector, PROXY_PEER_PORT};

use crate::desired::contains;
use crate::join::subnet;
use crate::servers::Server;
use crate::store::Tx;

pub(super) async fn note_server(
    tx: &mut Tx,
    server: &Server,
    proxy: Option<String>,
) -> Result<bool, sqlx::Error> {
    let Some(proxy) = proxy else {
        return Ok(false);
    };
    let changed = sqlx::query(
        "UPDATE servers SET proxy_address = $1 WHERE id = $2 AND proxy_address IS DISTINCT FROM $1",
    )
    .bind(proxy)
    .bind(server.id)
    .execute(&mut **tx)
    .await?
    .rows_affected();
    Ok(changed > 0)
}

/// [`note_server`] would write something.
pub(super) fn notes_change(server: &Server, proxy: Option<&str>) -> bool {
    proxy.is_some_and(|proxy| server.proxy_address.as_deref() != Some(proxy))
}

pub(super) fn proxy_address(server: &Server, reported: Option<&str>) -> Option<String> {
    let addr = reported?.parse::<SocketAddr>().ok()?;
    let on_subnet = server
        .node_index
        .is_some_and(|node| contains(&subnet(node), addr.ip()));
    (on_subnet && addr.port() == PROXY_PEER_PORT).then(|| addr.to_string())
}

pub(super) fn connectors(reported: &[Connector]) -> Vec<Connector> {
    let uuid = |id: &str| {
        id.len() == 36
            && id.char_indices().all(|(at, c)| match at {
                8 | 13 | 18 | 23 => c == '-',
                _ => c.is_ascii_hexdigit(),
            })
    };
    let sha256 = |hash: &str| {
        hash.len() == 64
            && hash
                .bytes()
                .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
    };
    let mut seen = HashSet::new();
    reported
        .iter()
        .filter(|c| uuid(&c.id) && sha256(&c.token_hash))
        .filter(|c| seen.insert(c.id.to_ascii_lowercase()))
        .map(|c| Connector {
            id: c.id.to_ascii_lowercase(),
            token_hash: c.token_hash.clone(),
        })
        .collect()
}

pub(super) fn unit_address(server: &Server, reported: Option<&str>) -> Option<String> {
    let ip = reported?.parse::<IpAddr>().ok()?;
    let on_subnet = server
        .node_index
        .is_some_and(|node| contains(&subnet(node), ip));
    on_subnet.then(|| ip.to_string())
}
