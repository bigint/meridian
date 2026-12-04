//! What a server should run: its mesh; on a node, the shared tunnel, the
//! routes to services other nodes serve and the other nodes' proxy
//! addresses; a unit for each service placed on it; and the units it
//! should remove.

use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::net::{IpAddr, SocketAddr};

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use meridian_proto::node::{self, Desired, Restart, RestartPolicy, Tunnel, Unit};
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::{DesiredError, key, service_of};
use crate::auth::keys::derive_key;
use crate::cloudflare;
use crate::deployments;
use crate::ingest;
use crate::join::{self, JoinError};
use crate::report::report;
use crate::servers::{self, Role, Server};
use crate::service::{self, Names, Service};
use crate::store::{self, Store};
use crate::vault::Vault;

/// `server`'s desired state, its revision filled in. `None` when the
/// server isn't on the mesh, or is deleted: it is told nothing.
/// `secret_key` is `MERIDIAN_SECRET_KEY`, the root of the mesh's preshared
/// keys.
///
/// A unit that can't be built (variables the vault can't open, settings
/// that don't fit) is left out and kept off the removals, so the node keeps
/// running what it has while the rest of its state still reaches it.
pub async fn desired_for(
    store: &Store,
    vault: Option<&Vault>,
    secret_key: &str,
    server: &Server,
) -> Result<Option<Desired>, DesiredError> {
    let mesh = match join::mesh(store, server).await {
        Ok(mesh) => mesh,
        Err(JoinError::NotFound) => return Ok(None),
        Err(err) => return Err(err.into()),
    };
    let mut conn = store.read().acquire().await?;
    let mut desired = Desired {
        mesh: wire_mesh(mesh, server.wg_public_key.as_deref(), secret_key),
        ..Desired::default()
    };
    // Only a node serves: a builder on the mesh runs no connector, so
    // Cloudflare never sends a request its way.
    if server.is_live_node() {
        desired.tunnel = cloudflare::tunnel_token(&mut *conn, vault)
            .await?
            .map(|token| Tunnel { token });
        desired.routes = routes(&mut conn, server.id, store::now()).await?;
        desired.proxy_peers = proxy_peers(&mut conn, server.id).await?;
    }
    let mut placed = HashSet::new();
    for svc in service::on_server(&mut *conn, server.id).await? {
        match unit(&mut conn, vault, &svc).await {
            Ok(Some(unit)) => {
                placed.insert(unit.key.clone());
                desired.units.push(unit);
            }
            Ok(None) => {}
            Err(DesiredError::Store(err)) => return Err(err.into()),
            Err(err) => {
                tracing::warn!(
                    server_id = server.id,
                    service_id = svc.id,
                    error = report(&err),
                    "desired state: the service's unit is left as it runs"
                );
                placed.insert(key(svc.id));
            }
        }
    }
    let reported = sqlx::query_as::<_, (String, String)>(
        "SELECT unit_key, status FROM unit_reports WHERE server_id = $1 ORDER BY unit_key",
    )
    .bind(server.id)
    .fetch_all(&mut *conn)
    .await?;
    desired.remove = reported
        .into_iter()
        .filter(|(unit_key, status)| !placed.contains(unit_key) && status != "removed")
        .map(|(unit_key, _)| unit_key)
        .collect();
    desired.revision = desired.compute_revision();
    Ok(Some(desired))
}

/// A server's place on the mesh, as the node reads it: `own_key` is its
/// WireGuard public key, without which its peers get no preshared key.
fn wire_mesh(mesh: join::Mesh, own_key: Option<&str>, secret_key: &str) -> node::Mesh {
    node::Mesh {
        address: mesh.address,
        subnet: mesh.subnet.unwrap_or_default(),
        listen_port: mesh.listen_port,
        peers: mesh
            .peers
            .into_iter()
            .map(|p| node::Peer {
                preshared_key: own_key
                    .map_or_default(|own| preshared_key(secret_key, own, &p.public_key)),
                public_key: p.public_key,
                endpoint: p.endpoint.unwrap_or_default(),
                allowed_ips: p.allowed_ips,
            })
            .collect(),
    }
}

/// The preshared key of the WireGuard pair `a`, `b` (their public keys),
/// base64: derived from the secret, so both ends get the same key without
/// it being stored, and a server with a new key gets new ones.
fn preshared_key(secret_key: &str, a: &str, b: &str) -> String {
    let (low, high) = if a <= b { (a, b) } else { (b, a) };
    STANDARD.encode(derive_key::<32>(
        secret_key,
        &format!("meridian mesh preshared key\0{low}\0{high}"),
    ))
}

/// The addresses the other live nodes' proxies forward from, sorted: each
/// node's proxy's own, which containers keep over the mesh. A control
/// node's mesh address too: its proxy is also on Meridian's own network,
/// and traffic it sends from there leaves masqueraded as that address. No
/// other node's mesh address, which anything on it outside `meridian`
/// leaves with.
async fn proxy_peers(conn: &mut PgConnection, server_id: i64) -> Result<Vec<IpAddr>, sqlx::Error> {
    let mut peers = BTreeSet::new();
    for node in servers::live_nodes(&mut *conn).await? {
        if node.id == server_id {
            continue;
        }
        if node.has_role(Role::Control)
            && let Some(index) = node.mesh_index
            && let Ok(ip) = join::address(index).parse::<IpAddr>()
        {
            peers.insert(ip);
        }
        if let Some(addr) = node
            .proxy_address
            .as_deref()
            .and_then(|addr| addr.parse::<SocketAddr>().ok())
        {
            peers.insert(addr.ip());
        }
    }
    Ok(peers.into_iter().collect())
}

/// A unit report as [`routes`] reads it, with its server.
#[derive(sqlx::FromRow)]
struct Reported {
    unit_key: String,
    server_id: i64,
    status: String,
    proxy_address: String,
    last_seen_at: Option<OffsetDateTime>,
    interval_seconds: Option<i64>,
}

/// Where each domain served on another node goes: the proxy of every live
/// node that serves its service. A node Meridian places the service on
/// serves it once its unit succeeded, and keeps serving while a later
/// deployment of the unit applies or fails: its proxy holds the old
/// container until the new one is healthy, so the route stays as long as
/// that container runs. A service moving between nodes is served by both
/// until the old one removes it: the old one while its unit, which
/// succeeded there, still runs. A node gone stale serves nothing, so
/// traffic stops going to one that died.
async fn routes(
    conn: &mut PgConnection,
    server_id: i64,
    now: OffsetDateTime,
) -> Result<BTreeMap<String, Vec<String>>, sqlx::Error> {
    let reported = sqlx::query_as::<_, Reported>(
        "SELECT unit_reports.unit_key, unit_reports.server_id, unit_reports.status,
             servers.proxy_address, servers.last_seen_at, servers.interval_seconds
           FROM unit_reports JOIN servers ON servers.id = unit_reports.server_id
           WHERE unit_reports.status IN ('succeeded', 'applying', 'failed')
             AND unit_reports.server_id <> $1
             AND servers.deleted_at IS NULL AND servers.proxy_address IS NOT NULL
           ORDER BY unit_reports.server_id",
    )
    .bind(server_id)
    .fetch_all(&mut *conn)
    .await?;
    if reported.is_empty() {
        return Ok(BTreeMap::new());
    }
    let placed: HashSet<(i64, i64)> = sqlx::query_as::<_, (i64, i64)>(
        "SELECT server_id, id FROM services WHERE server_id IS NOT NULL",
    )
    .fetch_all(&mut *conn)
    .await?
    .into_iter()
    .collect();
    let running: HashSet<(i64, i64)> = sqlx::query_as::<_, (i64, i64)>(
        "SELECT DISTINCT server_id, service_id
           FROM placements
           WHERE kind = 'app' AND state = 'running' AND service_id IS NOT NULL",
    )
    .fetch_all(&mut *conn)
    .await?
    .into_iter()
    .collect();
    let mut at: BTreeMap<i64, Vec<String>> = BTreeMap::new();
    for r in reported {
        let Some(service) = service_of(&r.unit_key) else {
            continue;
        };
        let here = (r.server_id, service);
        let (succeeded, runs) = (r.status == "succeeded", running.contains(&here));
        let serves = if placed.contains(&here) {
            succeeded || runs
        } else {
            succeeded && runs
        };
        if !serves || ingest::stale_at(r.last_seen_at, r.interval_seconds, now) {
            continue;
        }
        let addrs = at.entry(service).or_default();
        if !addrs.contains(&r.proxy_address) {
            addrs.push(r.proxy_address);
        }
    }
    let mut out = BTreeMap::new();
    if at.is_empty() {
        return Ok(out);
    }
    for addrs in at.values_mut() {
        addrs.sort();
    }
    let services: Vec<i64> = at.keys().copied().collect();
    let domains = sqlx::query_as::<_, (i64, String)>(
        "SELECT service_id, name FROM service_domains WHERE service_id = ANY($1)
           ORDER BY service_id, id",
    )
    .bind(services)
    .fetch_all(&mut *conn)
    .await?;
    for (service_id, name) in domains {
        if let Some(addrs) = at.get(&service_id) {
            out.insert(name, addrs.clone());
        }
    }
    Ok(out)
}

/// A service's unit from its current deployment; `None` while it has no
/// image to run.
async fn unit(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    svc: &Service,
) -> Result<Option<Unit>, DesiredError> {
    let Some(d) = deployments::current(&mut *conn, svc.id)
        .await?
        .filter(|d| !d.image.is_empty())
    else {
        return Ok(None);
    };
    let vars = match &d.variables {
        Some(sealed) => {
            let vault = vault.ok_or(DesiredError::NoVault(d.id))?;
            service::open_deployment_variables(vault, svc.id, sealed)?
        }
        None => BTreeMap::new(),
    };
    let domains = service::domains(&mut *conn, svc.id).await?;
    let settings = &d.settings;
    let names = Names {
        service: svc.name.clone(),
        project: svc.project_name.clone(),
        // The first domain added is the service's public one.
        public_domain: domains.first().cloned().unwrap_or_default(),
    };
    let policy = match settings.restart.policy.as_str() {
        "no" => RestartPolicy::No,
        "on-failure" => RestartPolicy::OnFailure,
        "always" => RestartPolicy::Always,
        _ => return Err(DesiredError::Settings(d.id)),
    };
    let command = if settings.start_command.is_empty() {
        Vec::new()
    } else {
        vec![
            "sh".to_owned(),
            "-c".to_owned(),
            settings.start_command.clone(),
        ]
    };
    let mut unit = Unit {
        key: key(svc.id),
        project: svc.project_id,
        service: svc.id,
        deployment: d.id,
        image: d.image.clone(),
        command,
        env: service::env(settings, &vars, &names),
        port: u16::try_from(settings.port).map_err(|_| DesiredError::Settings(d.id))?,
        domains,
        health_path: settings.health_path.clone(),
        restart: Restart {
            policy,
            max_retries: u32::try_from(settings.restart.max_retries)
                .map_err(|_| DesiredError::Settings(d.id))?,
        },
        fingerprint: String::new(),
    };
    unit.fingerprint = unit.compute_fingerprint();
    Ok(Some(unit))
}
