use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use uuid::Uuid;

use meridian_proto::node::{self, Desired, Export, Restart, Tunnel, Unit, UnitStatus};
use meridian_proto::runtime::report;
use time::OffsetDateTime;

use super::{
    CONTAINERS, DesiredError, Started, contains, heard_since, key, node_heard, service_of, volumes,
};
use crate::cloudflare;
use crate::deployments::Deployment;
use crate::ingest;
use crate::join;
use crate::placement::Targets;
use crate::regions;
use crate::servers::{Role, Server};
use crate::service::{self, Named, Names, Sealed, SourceKind};
use crate::store::{self, Presence, Seen, Store};
use crate::vault::Vault;
use crate::world::{Reported, World};

/// A unit that can't be built is left out and kept off the removals, so the node keeps running what it has.
pub async fn desired_for(
    world: &World,
    db: &Store,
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
    desired.servers = private_addresses(world.servers());
    desired.subnets = subnets(world.servers(), server.id);
    let targets = &world.targets;
    // Only a node serves: a builder runs no connector.
    if server.is_live_node() {
        serve(world, db, vault, presence, server, started, &mut desired).await?;
    }
    let mut placed = HashSet::new();
    for id in targets.on(server.id) {
        let Some(svc) = world.service(id) else {
            continue;
        };
        // A service moving here with its volume runs only once the old node sent its data.
        let volume_from = targets.moving(id).map(|m| m.deployment);
        if let Some(from) = volume_from
            && !volumes::ready(db, from).await
        {
            placed.insert(key(id));
            continue;
        }
        let Some(d) = &svc.current else {
            continue;
        };
        let registry = d
            .builder_id
            .and_then(|id| world.servers().find(|s| s.id == id))
            .map(|builder| builder.private_address().unwrap_or(Ipv4Addr::LOCALHOST));
        let found = Found {
            domains: svc.domains.clone(),
            credentials: svc.credentials.as_ref(),
            volume_from,
            registry,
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
    db: &Store,
    vault: &Vault,
    presence: &Presence,
    server: &Server,
    started: Started,
    desired: &mut Desired,
) -> Result<(), DesiredError> {
    // Only an edge takes public traffic, and the tunnel runs at most so many connectors.
    if connects(&world.targets.fleet.nodes, server) {
        desired.tunnel = world
            .tunnel(cloudflare::WORLD_TUNNEL)
            .map(|sealed| cloudflare::open_tunnel_token(vault, sealed))
            .transpose()?
            .map(|token| Tunnel { token });
    }
    let now = store::now();
    let elsewhere = elsewhere(world, presence, server.id, server.region(), now, started);
    if server.edge {
        desired.routes = elsewhere.routes;
    }
    desired.internal = elsewhere.internal;
    desired.proxy_peers = proxy_peers(&world.targets.fleet.nodes, server.id);
    desired.region = server.region().map(str::to_owned);
    desired.drop_volumes = world.dropped(now);
    for (service, m) in world.targets.moving_from(server.id) {
        desired.exports.push(Export {
            service,
            deployment: m.deployment,
            upload: !volumes::ready(db, m.deployment).await,
            volume: m.volume,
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

/// Whether the server runs the tunnel's connector: an edge among those `cloudflare::connectors` picks.
fn connects(nodes: &[Server], server: &Server) -> bool {
    server.is_edge() && cloudflare::connectors(nodes).contains(&server.id)
}

/// Every server's private address, sorted.
fn private_addresses<'a>(servers: impl Iterator<Item = &'a Server>) -> Vec<IpAddr> {
    let addresses: BTreeSet<IpAddr> = servers
        .filter_map(Server::private_address)
        .map(IpAddr::V4)
        .collect();
    addresses.into_iter().collect()
}

/// Every other node's containers' subnet, sorted.
fn subnets<'a>(servers: impl Iterator<Item = &'a Server>, server_id: Uuid) -> Vec<String> {
    let subnets: BTreeSet<String> = servers
        .filter(|s| s.id != server_id)
        .filter_map(|s| s.node_index)
        .map(join::subnet)
        .collect();
    subnets.into_iter().collect()
}

/// Each node proxy's address, plus a control node's private address.
fn proxy_peers(nodes: &[Server], server_id: Uuid) -> Vec<IpAddr> {
    let mut peers = BTreeSet::new();
    for node in nodes {
        if node.id == server_id {
            continue;
        }
        if node.has_role(Role::Control)
            && let Some(ip) = node.private_address()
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
    edge_region: Option<&str>,
    now: OffsetDateTime,
    started: Started,
) -> Elsewhere {
    let targets = &world.targets;
    let mut proxies: BTreeMap<Uuid, BTreeMap<Option<&str>, BTreeSet<&str>>> = BTreeMap::new();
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
                proxies
                    .entry(service)
                    .or_default()
                    .entry(node.region())
                    .or_default()
                    .insert(proxy);
            }
            addresses.entry(service).or_default().insert(ip);
        }
    }
    let mut out = Elsewhere::default();
    for (service, groups) in proxies {
        let Some(svc) = world.service(service) else {
            continue;
        };
        let Some(proxies) = nearest_group(groups, edge_region) else {
            continue;
        };
        for name in &svc.domains {
            let proxies = proxies.iter().map(|proxy| (*proxy).to_owned()).collect();
            out.routes.insert(name.clone(), proxies);
        }
    }
    // Every project's, not only those here: the node's firewall drops what arrives from another
    // project's address, and its resolver answers each container only its own project's names.
    for (service, ips) in addresses {
        let Some(svc) = world.service(service) else {
            continue;
        };
        out.internal
            .entry(svc.named.project_id)
            .or_default()
            .insert(svc.named.name.clone(), ips.into_iter().collect());
    }
    out
}

/// The proxies in the edge's own region, else in the nearest region; a missing region is the farthest.
fn nearest_group<'a>(
    groups: BTreeMap<Option<&str>, BTreeSet<&'a str>>,
    edge_region: Option<&str>,
) -> Option<BTreeSet<&'a str>> {
    let from = edge_region.and_then(regions::get);
    let distance = |code: Option<&str>| match (from, code.and_then(regions::get)) {
        (Some(a), Some(b)) => regions::distance_km(a, b),
        _ => f64::INFINITY,
    };
    groups
        .into_iter()
        .min_by(|(a, _), (b, _)| {
            distance(*a)
                .total_cmp(&distance(*b))
                .then(a.is_none().cmp(&b.is_none()))
        })
        .map(|(_, proxies)| proxies)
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
    registry: Option<Ipv4Addr>,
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
        registry,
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
        region: server.region().unwrap_or_default().to_owned(),
        // A copy is the service on one server: the same id every deploy, and no other copy's.
        replica: Uuid::from_u128(svc.id.as_u128() ^ server.id.as_u128()),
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
        volume_id: settings.volume_path.as_ref().and(settings.volume_id),
        volume_from,
        memory_mib: fits(settings.memory_mib)?,
        cpu_millicores: fits(settings.cpu_millicores)?,
        registry_auth,
        fingerprint: String::new(),
    };
    unit.fingerprint = unit.compute_fingerprint();
    // After the fingerprint, so a builder that moves doesn't redeploy everything.
    if let Some(registry) = registry
        && settings.source.kind != SourceKind::Image
    {
        unit.image = crate::buildjobs::pull_from(&unit.image, registry);
    }
    Ok(Some(unit))
}
