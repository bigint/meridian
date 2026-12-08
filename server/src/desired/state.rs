use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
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
use crate::deployments::{self, Deployment};
use crate::ingest;
use crate::join;
use crate::placement::Targets;
use crate::servers::{self, Role, Server};
use crate::service::{self, Named, Names, Sealed, SourceKind};
use crate::store::{self, Presence, Seen, Store};
use crate::vault::Vault;

/// A unit that can't be built is left out and kept off the removals, so the node keeps running what it has.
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
    // Only a node serves: a builder runs no connector.
    if server.is_live_node() {
        serve(
            &mut conn,
            vault,
            store.presence(),
            &targets,
            server,
            started,
            &mut desired,
        )
        .await?;
    }
    let services = service::with_ids(&mut *conn, &targets.on(server.id)).await?;
    let ids: Vec<Uuid> = services.iter().map(|svc| svc.id).collect();
    let current: Vec<Uuid> = ids.iter().filter_map(|id| targets.current(*id)).collect();
    let mut runs: HashMap<Uuid, Deployment> = deployments::with_ids(&mut *conn, &current)
        .await?
        .into_iter()
        .map(|d| (d.service_id, d))
        .collect();
    let mut domains = service::domains_of(&mut *conn, &ids).await?;
    let credentials = service::sealed_credentials(&mut *conn, &ids).await?;
    let mut placed = HashSet::new();
    for svc in services {
        // A service moving here with its volume runs only once the old node sent its data.
        let volume_from = targets.moving(svc.id).map(|m| m.deployment);
        if let Some(from) = volume_from
            && !volumes::ready(from).await
        {
            placed.insert(key(svc.id));
            continue;
        }
        let Some(d) = runs.remove(&svc.id) else {
            continue;
        };
        let found = Found {
            domains: domains.remove(&svc.id).unwrap_or_default(),
            credentials: credentials.get(&svc.id),
            volume_from,
        };
        match unit(vault, server, &svc, &d, found) {
            Ok(Some(unit)) => {
                placed.insert(unit.key.clone());
                desired.units.push(unit);
            }
            Ok(None) => {}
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
    // A held service keeps its unit as it runs it until the deployment that moves it goes live.
    for service in targets.held_on(server.id) {
        placed.insert(key(service));
    }
    desired.remove = removals(&mut conn, server.id, &placed).await?;
    desired.revision = desired.compute_revision();
    Ok(Some(desired))
}

async fn serve(
    conn: &mut PgConnection,
    vault: &Vault,
    presence: &Presence,
    targets: &Targets,
    server: &Server,
    started: Started,
    desired: &mut Desired,
) -> Result<(), DesiredError> {
    desired.tunnel = cloudflare::tunnel_token(&mut *conn, vault)
        .await?
        .map(|token| Tunnel { token });
    let elsewhere = elsewhere(conn, presence, targets, server.id, store::now(), started).await?;
    desired.routes = elsewhere.routes;
    desired.internal = elsewhere.internal;
    desired.proxy_peers = proxy_peers(conn, server.id).await?;
    desired.region = Some(region(server));
    desired.drop_volumes = service::deleted_with_volume(&mut *conn, store::now()).await?;
    for (service, m) in targets.moving_from(server.id) {
        desired.exports.push(Export {
            service,
            deployment: m.deployment,
            upload: !volumes::ready(m.deployment).await,
        });
    }
    Ok(())
}

async fn removals(
    conn: &mut PgConnection,
    server_id: Uuid,
    placed: &HashSet<String>,
) -> Result<Vec<String>, sqlx::Error> {
    let reported = sqlx::query_as::<_, UnitReported>(
        "SELECT unit_key, status FROM unit_reports WHERE server_id = $1 ORDER BY unit_key",
    )
    .bind(server_id)
    .fetch_all(&mut *conn)
    .await?;
    Ok(reported
        .into_iter()
        .filter(|r| !placed.contains(&r.unit_key) && r.status != UnitStatus::Removed)
        .map(|r| r.unit_key)
        .collect())
}

#[derive(sqlx::FromRow)]
struct UnitReported {
    unit_key: String,
    #[sqlx(try_from = "String")]
    status: UnitStatus,
}

fn region(server: &Server) -> String {
    server
        .labels
        .get("region")
        .map(|region| region.trim())
        .filter(|region| !region.is_empty())
        .unwrap_or(server.name.trim())
        .to_owned()
}

/// Each node proxy's own address, since subnet routes don't masquerade; plus a control node's tailnet address, which its traffic leaves as.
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

struct Elsewhere {
    routes: BTreeMap<String, Vec<String>>,
    internal: BTreeMap<Uuid, BTreeMap<String, Vec<IpAddr>>>,
}

/// A volume service is served only by its pinned node: a copy left on a node it moved from has other data.
async fn elsewhere(
    conn: &mut PgConnection,
    presence: &Presence,
    targets: &Targets,
    server_id: Uuid,
    now: OffsetDateTime,
    started: Started,
) -> Result<Elsewhere, sqlx::Error> {
    let mut out = Elsewhere {
        routes: BTreeMap::new(),
        internal: BTreeMap::new(),
    };
    let reported = reported_elsewhere(&mut *conn, server_id).await?;
    let mut proxies: BTreeMap<Uuid, BTreeSet<String>> = BTreeMap::new();
    let mut addresses: BTreeMap<Uuid, BTreeSet<IpAddr>> = BTreeMap::new();
    for r in reported {
        let seen = presence
            .seen(r.server_id)
            .over(r.last_seen_at, r.node_seen_at);
        let Some((service, ip)) = serving(&r, seen, targets, now, started) else {
            continue;
        };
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

async fn reported_elsewhere(
    conn: &mut PgConnection,
    server_id: Uuid,
) -> Result<Vec<Reported>, sqlx::Error> {
    sqlx::query_as::<_, Reported>(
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
    .await
}

fn serving(
    r: &Reported,
    seen: Seen,
    targets: &Targets,
    now: OffsetDateTime,
    started: Started,
) -> Option<(Uuid, IpAddr)> {
    let service = service_of(&r.unit_key)?;
    if !targets.runs(service, r.server_id)
        && !targets.holds(service, r.server_id)
        && targets.has_volume(service)
    {
        return None;
    }
    let ip = r
        .address
        .parse::<IpAddr>()
        .ok()
        .filter(|ip| contains(CONTAINERS, *ip))?;
    let snapshots_stale = ingest::stale_at(
        heard_since(seen.agent, started, ingest::stale_after(r.interval_seconds)),
        r.interval_seconds,
        now,
    );
    if snapshots_stale && !node_heard(seen.node, now, started) {
        return None;
    }
    Some((service, ip))
}

/// What [`unit`] needs beside the service and its deployment, read for every service at once.
struct Found<'a> {
    domains: Vec<String>,
    credentials: Option<&'a Sealed>,
    volume_from: Option<Uuid>,
}

fn unit(
    vault: &Vault,
    server: &Server,
    svc: &Named,
    d: &Deployment,
    found: Found<'_>,
) -> Result<Option<Unit>, DesiredError> {
    let Some(image) = d.image.clone() else {
        return Ok(None);
    };
    let vars = match &d.variables {
        Some(sealed) => service::open_deployment_variables(vault, svc.id, sealed)?,
        None => BTreeMap::new(),
    };
    let Found {
        domains,
        credentials,
        volume_from,
    } = found;
    let settings = &d.settings;
    // Credentials go only with an image from their own registry; a node never hands them to another.
    let registry_auth = match credentials {
        Some(sealed) if settings.source.kind == SourceKind::Image => sealed.open(vault, &image)?,
        _ => None,
    };
    let private_domain = node::private_domain(&svc.name);
    let names = Names {
        service: svc.name.clone(),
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
