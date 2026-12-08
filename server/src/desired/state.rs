use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::net::{IpAddr, SocketAddr};
use uuid::Uuid;

use meridian_proto::node::{self, Desired, Export, Restart, Tunnel, Unit, UnitStatus};
use meridian_proto::runtime::report;
use time::OffsetDateTime;

use super::{
    CONTAINERS, DesiredError, Started, contains, heard_since, key, mesh, node_heard, service_of,
    volumes,
};
use crate::cloudflare;
use crate::deployments::Deployment;
use crate::ingest;
use crate::join;
use crate::placement::Targets;
use crate::servers::{Role, Server};
use crate::service::{self, Named, Names, Sealed, SourceKind};
use crate::store::{self, Presence, Seen};
use crate::vault::Vault;
use crate::world::{Reported, World};

/// A unit that can't be built is left out and kept off the removals, so the node keeps running what it has.
pub async fn desired_for(
    world: &World,
    presence: &Presence,
    vault: &Vault,
    server: &Server,
    started: Started,
) -> Result<Option<Desired>, DesiredError> {
    if server.deleted_at.is_some() {
        return Ok(None);
    }
    let mut desired = Desired {
        server: server.id,
        subnet: server.node_index.map(join::subnet),
        ..Desired::default()
    };
    let now = store::now();
    let members: Vec<mesh::Member<'_>> = world
        .servers()
        .filter_map(|s| {
            let seen = presence.seen(s.id).over(s.last_seen_at, s.node_seen_at);
            let (agent, node) = crate::liveness::judge(seen, now, started);
            mesh::Member::of(s, agent || node)
        })
        .collect();
    desired.wireguard = mesh::wireguard(server.id, &members);
    let targets = &world.targets;
    // Only a node serves: a builder runs no connector.
    if server.is_live_node() {
        serve(world, vault, presence, server, started, &mut desired).await?;
    }
    let mut placed = HashSet::new();
    for id in targets.on(server.id) {
        let Some(svc) = world.service(id) else {
            continue;
        };
        // A service moving here with its volume runs only once the old node sent its data.
        let volume_from = targets.moving(id).map(|m| m.deployment);
        if let Some(from) = volume_from
            && !volumes::ready(from).await
        {
            placed.insert(key(id));
            continue;
        }
        let Some(d) = &svc.current else {
            continue;
        };
        let found = Found {
            domains: svc.domains.clone(),
            credentials: svc.credentials.as_ref(),
            volume_from,
        };
        match unit(vault, server, &svc.named, d, found) {
            Ok(Some(unit)) => {
                placed.insert(unit.key.clone());
                desired.units.push(unit);
            }
            Ok(None) => {}
            Err(err) => {
                tracing::warn!(
                    server_id = %server.id,
                    service_id = %id,
                    error = report(&err),
                    "desired state: the service's unit is left as it runs"
                );
                placed.insert(key(id));
            }
        }
    }
    // A held service keeps its unit as it runs it until the deployment that moves it goes live.
    for service in targets.held_on(server.id) {
        placed.insert(key(service));
    }
    desired.remove = removals(world.reported(server.id), &placed);
    desired.revision = desired.compute_revision();
    Ok(Some(desired))
}

async fn serve(
    world: &World,
    vault: &Vault,
    presence: &Presence,
    server: &Server,
    started: Started,
    desired: &mut Desired,
) -> Result<(), DesiredError> {
    let region = server.region();
    // Only an edge takes public traffic, and a tunnel runs at most so many connectors.
    if connects(&world.targets.fleet.nodes, server, &region) {
        desired.tunnel = world
            .tunnel(&region)
            .map(|sealed| cloudflare::open_tunnel_token(vault, sealed))
            .transpose()?
            .map(|token| Tunnel { token });
    }
    let now = store::now();
    // A node resolves private names only for the projects it runs.
    let targets = &world.targets;
    let projects: HashSet<Uuid> = targets
        .on(server.id)
        .into_iter()
        .chain(targets.held_on(server.id))
        .filter_map(|id| world.service(id))
        .map(|svc| svc.named.project_id)
        .collect();
    let elsewhere = elsewhere(world, presence, server.id, &projects, now, started);
    if server.edge {
        desired.routes = elsewhere.routes;
    }
    desired.internal = elsewhere.internal;
    desired.proxy_peers = proxy_peers(&world.targets.fleet.nodes, server.id);
    desired.region = Some(region);
    desired.drop_volumes = world.dropped(now);
    for (service, m) in world.targets.moving_from(server.id) {
        desired.exports.push(Export {
            service,
            deployment: m.deployment,
            upload: !volumes::ready(m.deployment).await,
        });
    }
    Ok(())
}

fn removals(reported: &[Reported], placed: &HashSet<String>) -> Vec<String> {
    reported
        .iter()
        .filter(|r| !placed.contains(&r.unit_key) && r.status != UnitStatus::Removed)
        .map(|r| r.unit_key.clone())
        .collect()
}

/// Whether the server runs its region's tunnel connector: an edge among the first of its region by id.
fn connects(nodes: &[Server], server: &Server, region: &str) -> bool {
    server.is_edge()
        && nodes
            .iter()
            .filter(|n| n.is_edge() && n.region() == region)
            .take(cloudflare::MAX_CONNECTORS)
            .any(|n| n.id == server.id)
}

/// Each node proxy's own address, since mesh routes don't masquerade; plus a control node's mesh address, which its traffic leaves as.
fn proxy_peers(nodes: &[Server], server_id: Uuid) -> Vec<IpAddr> {
    let mut peers = BTreeSet::new();
    for node in nodes {
        if node.id == server_id {
            continue;
        }
        if node.has_role(Role::Control)
            && let Some(ip) = node.mesh_address()
        {
            peers.insert(IpAddr::V4(ip));
        }
        if let Some(addr) = node
            .proxy_address
            .as_deref()
            .and_then(|addr| addr.parse::<SocketAddr>().ok())
        {
            peers.insert(addr.ip());
        }
    }
    peers.into_iter().collect()
}

#[derive(Default)]
struct Elsewhere {
    routes: BTreeMap<String, Vec<String>>,
    internal: BTreeMap<Uuid, BTreeMap<String, Vec<IpAddr>>>,
}

/// A volume service is served only by its pinned node: a copy left on a node it moved from has other data.
fn elsewhere(
    world: &World,
    presence: &Presence,
    server_id: Uuid,
    projects: &HashSet<Uuid>,
    now: OffsetDateTime,
    started: Started,
) -> Elsewhere {
    let targets = &world.targets;
    let mut proxies: BTreeMap<Uuid, BTreeSet<&str>> = BTreeMap::new();
    let mut addresses: BTreeMap<Uuid, BTreeSet<IpAddr>> = BTreeMap::new();
    for node in &targets.fleet.nodes {
        if node.id == server_id {
            continue;
        }
        let seen = presence
            .seen(node.id)
            .over(node.last_seen_at, node.node_seen_at);
        for r in world.reported(node.id) {
            if r.status == UnitStatus::Removed {
                continue;
            }
            let Some((service, ip)) = serving(r, node, seen, targets, now, started) else {
                continue;
            };
            if let Some(proxy) = node.proxy_address.as_deref() {
                proxies.entry(service).or_default().insert(proxy);
            }
            addresses.entry(service).or_default().insert(ip);
        }
    }
    let mut out = Elsewhere::default();
    for (service, proxies) in proxies {
        let Some(svc) = world.service(service) else {
            continue;
        };
        for name in &svc.domains {
            let proxies = proxies.iter().map(|proxy| (*proxy).to_owned()).collect();
            out.routes.insert(name.clone(), proxies);
        }
    }
    for (service, ips) in addresses {
        let Some(svc) = world
            .service(service)
            .filter(|svc| projects.contains(&svc.named.project_id))
        else {
            continue;
        };
        out.internal
            .entry(svc.named.project_id)
            .or_default()
            .insert(svc.named.name.clone(), ips.into_iter().collect());
    }
    out
}

fn serving(
    r: &Reported,
    node: &Server,
    seen: Seen,
    targets: &Targets,
    now: OffsetDateTime,
    started: Started,
) -> Option<(Uuid, IpAddr)> {
    let service = service_of(&r.unit_key)?;
    if !targets.runs(service, node.id)
        && !targets.holds(service, node.id)
        && targets.has_volume(service)
    {
        return None;
    }
    let ip = r
        .address
        .as_deref()?
        .parse::<IpAddr>()
        .ok()
        .filter(|ip| contains(CONTAINERS, *ip))?;
    let snapshots_stale = ingest::stale_at(
        heard_since(
            seen.agent,
            started,
            ingest::stale_after(node.interval_seconds),
        ),
        node.interval_seconds,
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
