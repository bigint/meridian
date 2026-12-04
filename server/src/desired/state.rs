//! What a server should run: its mesh; on a node, the shared tunnel and the
//! routes to services other nodes serve; a unit for each service placed on
//! it; and the units it should remove.

use std::collections::{BTreeMap, HashSet};

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use meridian_proto::node::{self, Desired, Restart, RestartPolicy, Tunnel, Unit};
use sqlx::PgConnection;

use super::{DesiredError, key, service_of};
use crate::auth::keys::derive_key;
use crate::cloudflare;
use crate::deployments;
use crate::join::{self, JoinError};
use crate::servers;
use crate::service::{self, Names, Service};
use crate::store::Store;
use crate::vault::Vault;

/// Server `id`'s desired state, its revision filled in. `None` when the
/// server isn't on the mesh, or is deleted: it is told nothing.
/// `secret_key` is `MERIDIAN_SECRET_KEY`, the root of the mesh's preshared
/// keys.
pub async fn desired_for(
    store: &Store,
    vault: Option<&Vault>,
    secret_key: &str,
    server_id: i64,
) -> Result<Option<Desired>, DesiredError> {
    let mesh = match join::mesh(store, server_id).await {
        Ok(mesh) => mesh,
        Err(JoinError::NotFound) => return Ok(None),
        Err(err) => return Err(err.into()),
    };
    let mut conn = store.read().acquire().await?;
    let Some(server) = servers::get(&mut *conn, server_id).await? else {
        return Ok(None);
    };
    let mut desired = Desired {
        mesh: wire_mesh(mesh, server.wg_public_key.as_deref(), secret_key),
        ..Desired::default()
    };
    // Only a node serves: a builder on the mesh runs no connector, so
    // Cloudflare never sends a request its way.
    let is_node = server.is_live_node();
    if is_node {
        desired.tunnel = cloudflare::tunnel_token(&mut *conn, vault)
            .await?
            .map(|token| Tunnel { token });
        desired.routes = routes(&mut conn, server_id).await?;
    }
    let mut placed = HashSet::new();
    for svc in service::on_server(&mut *conn, server_id).await? {
        if let Some(unit) = unit(&mut conn, vault, &svc).await? {
            placed.insert(unit.key.clone());
            desired.units.push(unit);
        }
    }
    let reported = sqlx::query_as::<_, (String, String)>(
        "SELECT unit_key, status FROM unit_reports WHERE server_id = $1 ORDER BY unit_key",
    )
    .bind(server_id)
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

/// Where each domain served on another node goes: the Torii of every live
/// node that serves its service. A node serves it once its unit succeeded,
/// and keeps serving while a later deployment of the unit applies or fails:
/// its Torii holds the old container until the new one is healthy, so the
/// route stays as long as that container runs. A service moving between
/// nodes is served by both until the old one removes it.
async fn routes(
    conn: &mut PgConnection,
    server_id: i64,
) -> Result<BTreeMap<String, Vec<String>>, sqlx::Error> {
    let reported = sqlx::query_as::<_, (String, i64, String, String)>(
        "SELECT unit_reports.unit_key, unit_reports.server_id, unit_reports.status,
             servers.torii_address
           FROM unit_reports JOIN servers ON servers.id = unit_reports.server_id
           WHERE unit_reports.status IN ('succeeded', 'applying', 'failed')
             AND servers.deleted_at IS NULL AND servers.torii_address IS NOT NULL
           ORDER BY unit_reports.server_id",
    )
    .fetch_all(&mut *conn)
    .await?;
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
    for (unit_key, unit_server_id, status, torii_address) in reported {
        let Some(service) = service_of(&unit_key) else {
            continue;
        };
        if unit_server_id == server_id {
            continue;
        }
        if status != "succeeded" && !running.contains(&(unit_server_id, service)) {
            continue;
        }
        let addrs = at.entry(service).or_default();
        if !addrs.contains(&torii_address) {
            addrs.push(torii_address);
        }
    }
    let mut out = BTreeMap::new();
    if at.is_empty() {
        return Ok(out);
    }
    for addrs in at.values_mut() {
        addrs.sort();
    }
    let domains = sqlx::query_as::<_, (i64, String)>(
        "SELECT service_id, name FROM service_domains ORDER BY service_id, id",
    )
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
