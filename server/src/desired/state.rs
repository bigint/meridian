//! What a server should run: on a node, its container subnet, the shared
//! tunnel, the
//! routes to services other nodes serve, the other nodes' proxy addresses,
//! its region and where private names have copies on other nodes; a unit for each
//! service that targets it (see `placement`); the units it should
//! remove; the volumes of deleted services it should delete; and the
//! services moving off it with their volumes.

use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::net::{IpAddr, SocketAddr};
use uuid::Uuid;

use meridian_proto::node::{self, Desired, Export, Restart, Tunnel, Unit, UnitStatus};
use meridian_proto::runtime::report;
use sqlx::PgConnection;
use time::OffsetDateTime;

use super::{
    CONTAINERS, DesiredError, Started, contains, heard_since, key, node_heard, service_of, volumes,
};
use crate::cloudflare;
use crate::deployments;
use crate::ingest;
use crate::join;
use crate::placement::Targets;
use crate::servers::{self, Role, Server};
use crate::service::{self, CredentialsError, Names, Service, SourceKind};
use crate::store::{self, Store};
use crate::vault::Vault;

/// `server`'s desired state, its revision filled in. `None` when the
/// server is deleted: it is told nothing. `started` is when this process
/// started (see [`super::heard_since`]).
///
/// A unit that can't be built (variables the vault can't open, settings
/// that don't fit) is left out and kept off the removals, so the node keeps
/// running what it has while the rest of its state still reaches it.
pub async fn desired_for(
    store: &Store,
    vault: &Vault,
    server: &Server,
    started: Started,
) -> Result<Option<Desired>, DesiredError> {
    if server.deleted_at.is_some() {
        return Ok(None);
    }
    let mut conn = store.read().acquire().await?;
    let mut desired = Desired {
        server: server.id,
        subnet: server.node_index.map(join::subnet),
        ..Desired::default()
    };
    let targets = Targets::load(&mut conn).await?;
    // Only a node serves: a builder runs no connector, so
    // Cloudflare never sends a request its way.
    if server.is_live_node() {
        desired.tunnel = cloudflare::tunnel_token(&mut *conn, vault)
            .await?
            .map(|token| Tunnel { token });
        let elsewhere = elsewhere(&mut conn, &targets, server.id, store::now(), started).await?;
        desired.routes = elsewhere.routes;
        desired.internal = elsewhere.internal;
        desired.proxy_peers = proxy_peers(&mut conn, server.id).await?;
        desired.region = Some(region(server));
        desired.drop_volumes = service::deleted_with_volume(&mut *conn, store::now()).await?;
        for (service, m) in targets.moving_from(server.id) {
            desired.exports.push(Export {
                service,
                deployment: m.deployment,
                upload: !volumes::ready(m.deployment).await,
            });
        }
    }
    let mut placed = HashSet::new();
    for svc in service::with_ids(&mut *conn, &targets.on(server.id)).await? {
        // A service moving here with its volume runs here only once the old
        // node sent its data, which its volume is made from first.
        let volume_from = targets.moving(svc.id).map(|m| m.deployment);
        if let Some(from) = volume_from
            && !volumes::ready(from).await
        {
            placed.insert(key(svc.id));
            continue;
        }
        match unit(&mut conn, vault, server, &svc, volume_from).await {
            Ok(Some(unit)) => {
                placed.insert(unit.key.clone());
                desired.units.push(unit);
            }
            Ok(None) => {}
            Err(DesiredError::Store(err)) => return Err(err.into()),
            Err(err) => {
                tracing::warn!(
                    server_id = %server.id,
                    service_id = %svc.id,
                    error = report(&err),
                    "desired state: the service's unit is left as it runs"
                );
                placed.insert(key(svc.id));
            }
        }
    }
    // A service held on the node keeps the unit it runs, as it runs it,
    // until the deployment that moves it elsewhere goes live.
    for service in targets.held_on(server.id) {
        placed.insert(key(service));
    }
    let reported = sqlx::query_as::<_, UnitReported>(
        "SELECT unit_key, status FROM unit_reports WHERE server_id = $1 ORDER BY unit_key",
    )
    .bind(server.id)
    .fetch_all(&mut *conn)
    .await?;
    desired.remove = reported
        .into_iter()
        .filter(|r| !placed.contains(&r.unit_key) && r.status != UnitStatus::Removed)
        .map(|r| r.unit_key)
        .collect();
    desired.revision = desired.compute_revision();
    Ok(Some(desired))
}

/// A unit a node reported, and where it stands.
#[derive(sqlx::FromRow)]
struct UnitReported {
    unit_key: String,
    #[sqlx(try_from = "String")]
    status: UnitStatus,
}

/// `server`'s region, its proxy's hop in each request's trace: its
/// `region` label, else its name.
fn region(server: &Server) -> String {
    server
        .labels
        .get("region")
        .map(|region| region.trim())
        .filter(|region| !region.is_empty())
        .unwrap_or(server.name.trim())
        .to_owned()
}

/// The addresses the other live nodes' proxies forward from, sorted: each
/// node's proxy's own, which containers keep across the tailnet, since
/// subnet routes don't masquerade. A control node's tailnet address too:
/// its proxy is also on Meridian's own network, and traffic it sends from
/// there leaves masqueraded as that address. No other node's tailnet
/// address, which anything on it outside `meridian` leaves with.
async fn proxy_peers(conn: &mut PgConnection, server_id: Uuid) -> Result<Vec<IpAddr>, sqlx::Error> {
    let mut peers = BTreeSet::new();
    for node in servers::live_nodes(&mut *conn).await? {
        if node.id == server_id {
            continue;
        }
        if node.has_role(Role::Control)
            && let Some(ip) = node
                .tailnet_ip
                .as_deref()
                .and_then(|ip| ip.parse::<IpAddr>().ok())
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
    server_id: Uuid,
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
    internal: BTreeMap<Uuid, BTreeMap<String, Vec<IpAddr>>>,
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
/// has a volume is served by the node it is pinned to alone, and, while
/// that deployment moves it, by the node its active deployment is held on:
/// a copy left on a node it moved from has other data, and is never named.
/// A node serves nothing once both its snapshot agent and its meridian-node
/// went quiet, counted from no earlier than when this process `started`
/// (see [`super::heard_since`]), so traffic stops going to one that died,
/// but not to one only Meridian's own outage, or a snapshot agent backing
/// off, kept quiet.
async fn elsewhere(
    conn: &mut PgConnection,
    targets: &Targets,
    server_id: Uuid,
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
    let mut proxies: BTreeMap<Uuid, BTreeSet<String>> = BTreeMap::new();
    let mut addresses: BTreeMap<Uuid, BTreeSet<IpAddr>> = BTreeMap::new();
    for r in reported {
        let Some(service) = service_of(&r.unit_key) else {
            continue;
        };
        if !targets.runs(service, r.server_id)
            && !targets.holds(service, r.server_id)
            && targets.has_volume(service)
        {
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
    let services: Vec<Uuid> = proxies.keys().chain(addresses.keys()).copied().collect();
    if services.is_empty() {
        return Ok(out);
    }
    let domains = sqlx::query_as::<_, (Uuid, String)>(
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
    let names = sqlx::query_as::<_, (Uuid, String, Uuid)>(
        "SELECT id, name, project_id FROM services WHERE id = ANY($1)",
    )
    .bind(&services)
    .fetch_all(&mut *conn)
    .await?;
    for (service_id, service, project) in names {
        if let Some(ips) = addresses.get(&service_id) {
            out.internal
                .entry(project)
                .or_default()
                .insert(service, ips.iter().copied().collect());
        }
    }
    Ok(out)
}

/// A service's unit from its current deployment, its volume made from
/// `volume_from`'s data when that deployment moves it here; `None` while it
/// has no image to run.
async fn unit(
    conn: &mut PgConnection,
    vault: &Vault,
    server: &Server,
    svc: &Service,
    volume_from: Option<Uuid>,
) -> Result<Option<Unit>, DesiredError> {
    let Some(d) = deployments::current(&mut *conn, svc.id).await? else {
        return Ok(None);
    };
    let Some(image) = d.image.clone() else {
        return Ok(None);
    };
    let vars = match &d.variables {
        Some(sealed) => service::open_deployment_variables(vault, svc.id, sealed)?,
        None => BTreeMap::new(),
    };
    let domains = service::domains(&mut *conn, svc.id).await?;
    let settings = &d.settings;
    // An image someone else built may be private; one built here never is.
    // The service's credentials go with it only when they are for its
    // registry: a node never hands them to another.
    let registry_auth = if settings.source.kind == SourceKind::Image {
        service::credentials(&mut *conn, vault, svc.id, &image)
            .await
            .map_err(|err| match err {
                CredentialsError::Store(err) => DesiredError::Store(err),
                err @ CredentialsError::Vault { .. } => err.into(),
            })?
    } else {
        None
    };
    let private_domain = node::private_domain(&svc.name);
    let names = Names {
        service: svc.name.clone(),
        project: svc.project_name.clone(),
        // The first domain added is the service's public one.
        public_domain: domains.first().cloned().unwrap_or_default(),
        private_domain: private_domain.clone(),
        node: server.name.trim().to_owned(),
        commit: d.commit_sha.clone().unwrap_or_default(),
    };
    let command = settings
        .start_command
        .as_ref()
        .map_or_else(Vec::new, |command| {
            vec!["sh".to_owned(), "-c".to_owned(), command.clone()]
        });
    let fits = |n: i64| u32::try_from(n).map_err(|_| DesiredError::Settings(d.id));
    let mut unit = Unit {
        key: key(svc.id),
        project: svc.project_id,
        service: svc.id,
        deployment: d.id,
        image,
        command,
        env: service::env(settings, &vars, &names),
        port: u16::try_from(settings.port).map_err(|_| DesiredError::Settings(d.id))?,
        domains,
        health_path: settings.health_path.clone(),
        health_timeout: fits(settings.health_timeout)?,
        restart: Restart {
            policy: settings.restart.policy,
            max_retries: u32::try_from(settings.restart.max_retries)
                .map_err(|_| DesiredError::Settings(d.id))?,
        },
        private_domain,
        volume: settings.volume_path.clone(),
        volume_from,
        memory_mib: fits(settings.memory_mib)?,
        cpu_millicores: fits(settings.cpu_millicores)?,
        registry_auth,
        fingerprint: String::new(),
    };
    unit.fingerprint = unit.compute_fingerprint();
    Ok(Some(unit))
}
