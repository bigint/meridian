use std::collections::HashSet;
use std::net::{IpAddr, SocketAddr};
use uuid::Uuid;

use meridian_proto::node::{Connector, MAX_CONNECTORS, PROXY_PEER_PORT, Report, mesh};

use crate::desired::contains;
use crate::join::subnet;
use crate::servers::Server;
use crate::store::Tx;
use crate::world::World;

pub(super) async fn note_server(
    tx: &mut Tx,
    server: &Server,
    report: &Report,
    proxy: Option<String>,
    seen: Option<IpAddr>,
    nat: &[(Uuid, IpAddr)],
) -> Result<bool, sqlx::Error> {
    let mut moved = false;
    if let Some(proxy) = proxy {
        moved |= set(tx, server.id, PROXY_ADDRESS, proxy).await?;
    }
    if let Some(lan) = lan(report) {
        moved |= set(tx, server.id, LAN_ADDRESS, lan).await?;
    }
    if let Some(ip) = seen {
        moved |= set(tx, server.id, PUBLIC_IP, ip.to_string()).await?;
    }
    for (peer, ip) in nat {
        moved |= set(tx, *peer, NAT_IP, ip.to_string()).await?;
    }
    Ok(moved)
}

/// The servers behind NAT this report places at a new public address. Only a server with an
/// endpoint is dialled, so only its report says where others dial from.
pub(super) fn nat_moves(world: &World, server: &Server, report: &Report) -> Vec<(Uuid, IpAddr)> {
    if server.endpoint.is_none() {
        return Vec::new();
    }
    report
        .peers_from
        .iter()
        .filter(|(_, ip)| mesh::is_public(**ip))
        .filter_map(|(key, ip)| {
            let peer = world
                .servers()
                .find(|s| s.wg_key.as_deref() == Some(key.as_str()))?;
            let moved = peer.endpoint.is_none() && peer.nat_ip != Some(ip.to_string());
            moved.then_some((peer.id, *ip))
        })
        .collect()
}

/// [`note_server`] would write something.
pub(super) fn notes_change(
    server: &Server,
    report: &Report,
    proxy: Option<&str>,
    seen: Option<IpAddr>,
    nat: &[(Uuid, IpAddr)],
) -> bool {
    let differs = |stored: Option<&str>, next: Option<String>| {
        next.is_some_and(|next| stored != Some(next.as_str()))
    };
    proxy.is_some_and(|proxy| server.proxy_address.as_deref() != Some(proxy))
        || differs(server.lan_address.as_deref(), lan(report))
        || differs(server.public_ip.as_deref(), seen.map(|ip| ip.to_string()))
        || !nat.is_empty()
}

fn lan(report: &Report) -> Option<String> {
    report
        .lan
        .as_deref()
        .and_then(mesh::lan)
        .map(|ip| ip.to_string())
}

const PROXY_ADDRESS: &str =
    "UPDATE servers SET proxy_address = $1 WHERE id = $2 AND proxy_address IS DISTINCT FROM $1";
const LAN_ADDRESS: &str =
    "UPDATE servers SET lan_address = $1 WHERE id = $2 AND lan_address IS DISTINCT FROM $1";
const PUBLIC_IP: &str =
    "UPDATE servers SET public_ip = $1 WHERE id = $2 AND public_ip IS DISTINCT FROM $1";
const NAT_IP: &str = "UPDATE servers SET nat_ip = $1
   WHERE id = $2 AND deleted_at IS NULL AND endpoint IS NULL AND nat_ip IS DISTINCT FROM $1";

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
