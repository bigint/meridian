//! What a server should run: its mesh; on a node, the shared tunnel, the
//! routes to services other nodes serve, the other nodes' proxy addresses
//! and where private names have copies on other nodes; a unit for each
//! service that targets it (see `placement`); the units it should
//! remove; and the volumes of deleted services it should delete.

use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::net::{IpAddr, SocketAddr};

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use meridian_proto::node::{self, Desired, Restart, RestartPolicy, Tunnel, Unit};
use meridian_proto::runtime::report;
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::{
    CONTAINERS, DesiredError, Started, contains, heard_since, key, node_heard, service_of,
};
use crate::auth::keys::derive_key;
use crate::cloudflare;
use crate::deployments;
use crate::ingest;
use crate::join::{self, JoinError};
use crate::placement::Targets;
use crate::servers::{self, Role, Server};
use crate::service::{self, CredentialsError, KIND_IMAGE, Names, Service};
use crate::store::{self, Store};
use crate::vault::Vault;

/// `server`'s desired state, its revision filled in. `None` when the
/// server isn't on the mesh, or is deleted: it is told nothing.
/// `secret_key` is `MERIDIAN_SECRET_KEY`, the root of the mesh's preshared
/// keys; `started` is when this process started (see [`super::heard_since`]).
///
/// A unit that can't be built (variables the vault can't open, settings
/// that don't fit) is left out and kept off the removals, so the node keeps
/// running what it has while the rest of its state still reaches it.
pub async fn desired_for(
    store: &Store,
    vault: Option<&Vault>,
    secret_key: &str,
    server: &Server,
    started: Started,
) -> Result<Option<Desired>, DesiredError> {
    let mesh = match join::mesh(store, server).await {
        Ok(mesh) => mesh,
        Err(JoinError::NotFound) => return Ok(None),
        Err(err) => return Err(err.into()),
    };
    let mut conn = store.read().acquire().await?;
    let mut desired = Desired {
        server: server.id,
        mesh: wire_mesh(mesh, server.wg_public_key.as_deref(), secret_key),
        ..Desired::default()
    };
    let targets = Targets::load(&mut conn).await?;
    // Only a node serves: a builder on the mesh runs no connector, so
    // Cloudflare never sends a request its way.
    if server.is_live_node() {
        desired.tunnel = cloudflare::tunnel_token(&mut *conn, vault)
            .await?
            .map(|token| Tunnel { token });
        let elsewhere = elsewhere(&mut conn, &targets, server.id, store::now(), started).await?;
        desired.routes = elsewhere.routes;
        desired.internal = elsewhere.internal;
        desired.proxy_peers = proxy_peers(&mut conn, server.id).await?;
        desired.drop_volumes = service::deleted_with_volume(&mut *conn, store::now()).await?;
    }
    let mut placed = HashSet::new();
    for svc in service::with_ids(&mut *conn, &targets.on(server.id)).await? {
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

/// A unit report with a container serving it, as [`elsewhere`] reads it,
/// with its server.
#[derive(sqlx::FromRow)]
struct Reported {
    unit_key: String,
    server_id: i64,
    address: String,
    proxy_address: Option<String>,
    last_seen_at: Option<OffsetDateTime>,
    interval_seconds: Option<i64>,
    node_seen_at: Option<OffsetDateTime>,
}

/// Where the services other nodes serve are: [`Desired::routes`] and
/// [`Desired::internal`].
struct Elsewhere {
    routes: BTreeMap<String, Vec<String>>,
    internal: BTreeMap<String, Vec<IpAddr>>,
}

/// Where each service served on another live node is: that node's proxy,
/// for each of the service's domains, and its container's address, for the
/// service's private name (only an address inside the container range).
///
/// A node serves a service while it reports a container serving its unit
/// (`unit_reports.address`), which meridian-node keeps current: none until
/// a first deploy there succeeded, when its proxy routes the service; the
/// old container while a later deployment applies or fails, since the node
/// holds it until the new one is healthy; and none once that container
/// died. A node a service without a volume no longer targets (a project
/// leaving the node) serves it the same way until it removes the unit, so
/// traffic keeps flowing while it moves. A service whose current deployment
/// has a volume is served by the node it is pinned to alone: a copy left on
/// the node it moved from has other data, and is never named.
/// A node serves nothing once both its snapshot agent and its meridian-node
/// went quiet, counted from no earlier than when this process `started`
/// (see [`super::heard_since`]), so traffic stops going to one that died,
/// but not to one only Meridian's own outage, or a snapshot agent backing
/// off, kept quiet.
async fn elsewhere(
    conn: &mut PgConnection,
    targets: &Targets,
    server_id: i64,
    now: OffsetDateTime,
    started: Started,
) -> Result<Elsewhere, sqlx::Error> {
    let mut out = Elsewhere {
        routes: BTreeMap::new(),
        internal: BTreeMap::new(),
    };
    let reported = sqlx::query_as::<_, Reported>(
        "SELECT unit_reports.unit_key, unit_reports.server_id, unit_reports.address,
             servers.proxy_address, servers.last_seen_at, servers.interval_seconds,
             servers.node_seen_at
           FROM unit_reports JOIN servers ON servers.id = unit_reports.server_id
           WHERE unit_reports.status <> 'removed' AND unit_reports.address IS NOT NULL
             AND unit_reports.server_id <> $1
             AND servers.deleted_at IS NULL AND servers.node_index IS NOT NULL
           ORDER BY unit_reports.server_id",
    )
    .bind(server_id)
    .fetch_all(&mut *conn)
    .await?;
    let mut proxies: BTreeMap<i64, BTreeSet<String>> = BTreeMap::new();
    let mut addresses: BTreeMap<i64, BTreeSet<IpAddr>> = BTreeMap::new();
    for r in reported {
        let Some(service) = service_of(&r.unit_key) else {
            continue;
        };
        if !targets.runs(service, r.server_id) && targets.has_volume(service) {
            continue;
        }
        let Some(ip) = r
            .address
            .parse::<IpAddr>()
            .ok()
            .filter(|ip| contains(CONTAINERS, *ip))
        else {
            continue;
        };
        let snapshots_stale = ingest::stale_at(
            heard_since(
                r.last_seen_at,
                started,
                ingest::stale_after(r.interval_seconds),
            ),
            r.interval_seconds,
            now,
        );
        if snapshots_stale && !node_heard(r.node_seen_at, now, started) {
            continue;
        }
        if let Some(proxy) = r.proxy_address {
            proxies.entry(service).or_default().insert(proxy);
        }
        addresses.entry(service).or_default().insert(ip);
    }
    let services: Vec<i64> = proxies.keys().chain(addresses.keys()).copied().collect();
    if services.is_empty() {
        return Ok(out);
    }
    let domains = sqlx::query_as::<_, (i64, String)>(
        "SELECT service_id, name FROM service_domains WHERE service_id = ANY($1)
           ORDER BY service_id, id",
    )
    .bind(&services)
    .fetch_all(&mut *conn)
    .await?;
    for (service_id, name) in domains {
        if let Some(proxies) = proxies.get(&service_id) {
            out.routes.insert(name, proxies.iter().cloned().collect());
        }
    }
    let names = sqlx::query_as::<_, (i64, String, String)>(
        "SELECT services.id, services.name, projects.name
           FROM services JOIN projects ON projects.id = services.project_id
           WHERE services.id = ANY($1)",
    )
    .bind(&services)
    .fetch_all(&mut *conn)
    .await?;
    for (service_id, service, project) in names {
        if let Some(ips) = addresses.get(&service_id) {
            out.internal.insert(
                node::private_domain(&service, &project),
                ips.iter().copied().collect(),
            );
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
    // An image someone else built may be private; one built here never is.
    // The service's credentials go with it only when they are for its
    // registry: a node never hands them to another.
    let registry_auth = if settings.source.kind == KIND_IMAGE {
        service::credentials(&mut *conn, vault, svc.id, &d.image)
            .await
            .map_err(|err| match err {
                CredentialsError::Store(err) => DesiredError::Store(err),
                err => err.into(),
            })?
    } else {
        None
    };
    let private_domain = node::private_domain(&svc.name, &svc.project_name);
    let names = Names {
        service: svc.name.clone(),
        project: svc.project_name.clone(),
        // The first domain added is the service's public one.
        public_domain: domains.first().cloned().unwrap_or_default(),
        private_domain: private_domain.clone(),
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
    let fits = |n: i64| u32::try_from(n).map_err(|_| DesiredError::Settings(d.id));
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
        health_timeout: fits(settings.health_timeout)?,
        restart: Restart {
            policy,
            max_retries: u32::try_from(settings.restart.max_retries)
                .map_err(|_| DesiredError::Settings(d.id))?,
        },
        private_domain,
        volume: settings.volume_path.clone(),
        memory_mib: fits(settings.memory_mib)?,
        cpu_millicores: fits(settings.cpu_millicores)?,
        registry_auth,
        fingerprint: String::new(),
    };
    unit.fingerprint = unit.compute_fingerprint();
    Ok(Some(unit))
}
