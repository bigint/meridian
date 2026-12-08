use std::collections::HashSet;
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use uuid::Uuid;

use meridian_proto::node::{Connector, MAX_CONNECTORS, PROXY_PEER_PORT, Report, tailnet_name};

use crate::desired::contains;
use crate::join::subnet;
use crate::servers::Server;
use crate::store::Tx;

pub(super) async fn note_server(
    tx: &mut Tx,
    server: &Server,
    report: &Report,
    proxy: Option<String>,
) -> Result<bool, sqlx::Error> {
    let mut moved = false;
    if let Some(proxy) = proxy {
        moved |= set(tx, server.id, PROXY_ADDRESS, proxy).await?;
    }
    if let Some(name) = report.tailnet_name.as_deref().and_then(tailnet_name) {
        moved |= set(tx, server.id, TAILNET_NAME, name).await?;
    }
    if let Some(ip) = report.tailnet_ip.as_deref().and_then(tailnet_ip) {
        moved |= set(tx, server.id, TAILNET_IP, ip).await?;
    }
    Ok(moved)
}

/// [`note_server`] would write something.
pub(super) fn notes_change(server: &Server, report: &Report, proxy: Option<&str>) -> bool {
    let differs = |stored: Option<&str>, next: Option<String>| {
        next.is_some_and(|next| stored != Some(next.as_str()))
    };
    proxy.is_some_and(|proxy| server.proxy_address.as_deref() != Some(proxy))
        || differs(
            server.tailnet_name.as_deref(),
            report.tailnet_name.as_deref().and_then(tailnet_name),
        )
        || differs(
            server.tailnet_ip.as_deref(),
            report.tailnet_ip.as_deref().and_then(tailnet_ip),
        )
}

const PROXY_ADDRESS: &str =
    "UPDATE servers SET proxy_address = $1 WHERE id = $2 AND proxy_address IS DISTINCT FROM $1";
const TAILNET_NAME: &str =
    "UPDATE servers SET tailnet_name = $1 WHERE id = $2 AND tailnet_name IS DISTINCT FROM $1";
const TAILNET_IP: &str =
    "UPDATE servers SET tailnet_ip = $1 WHERE id = $2 AND tailnet_ip IS DISTINCT FROM $1";

async fn set<T>(tx: &mut Tx, id: Uuid, update: &'static str, value: T) -> Result<bool, sqlx::Error>
where
    T: for<'q> sqlx::Encode<'q, sqlx::Postgres> + sqlx::Type<sqlx::Postgres> + Send,
{
    let changed = sqlx::query(update)
        .bind(value)
        .bind(id)
        .execute(&mut **tx)
        .await?
        .rows_affected();
    Ok(changed > 0)
}

pub(super) fn proxy_address(server: &Server, reported: Option<&str>) -> Option<String> {
    if server.deleted_at.is_some() {
        return None;
    }
    let addr = reported?.parse::<SocketAddr>().ok()?;
    let on_subnet = server
        .node_index
        .is_some_and(|node| contains(&subnet(node), addr.ip()));
    (on_subnet && addr.port() == PROXY_PEER_PORT).then(|| addr.to_string())
}

fn tailnet_ip(reported: &str) -> Option<String> {
    let ip = reported.trim().parse::<Ipv4Addr>().ok()?;
    let [a, b, ..] = ip.octets();
    (a == 100 && (64..128).contains(&b)).then(|| ip.to_string())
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
        .take(MAX_CONNECTORS)
        .map(|c| Connector {
            id: c.id.to_ascii_lowercase(),
            token_hash: c.token_hash.clone(),
        })
        .collect()
}

pub(super) fn unit_address(server: &Server, reported: Option<&str>) -> Option<String> {
    if server.deleted_at.is_some() {
        return None;
    }
    let ip = reported?.parse::<IpAddr>().ok()?;
    let on_subnet = server
        .node_index
        .is_some_and(|node| contains(&subnet(node), ip));
    on_subnet.then(|| ip.to_string())
}
