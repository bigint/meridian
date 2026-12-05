//! A join: one use of a join token, which adds the server (or takes back
//! its live row when the same machine joined before) with its place on the
//! mesh and a new agent token of its own.

use std::collections::HashSet;
use std::net::IpAddr;

use meridian_proto::node::{JoinRequest, JoinResult, Role as WireRole};
use sqlx::types::Json;
use time::OffsetDateTime;

use super::{JoinError, MAX_NODES, MAX_SERVERS, address, subnet, wg_key};
use crate::agents;
use crate::events::{self, Event, Subject, SubjectType};
use crate::ingest;
use crate::servers::{self, Role, Server};
use crate::store::{Store, Tx};

/// Uses `request`'s token once to add its server. The server gets the
/// lowest free mesh index, and the lowest free node index when it is a
/// node; a machine joining again keeps its indexes, but only with the
/// WireGuard key it kept on disk, since a machine id alone is the client's
/// word, and only once its old agent has gone quiet. Every other server
/// takes the address, port and key as a WireGuard peer, so each is checked
/// before the token is spent.
pub async fn join(
    store: &Store,
    request: &JoinRequest,
    now: OffsetDateTime,
) -> Result<JoinResult, JoinError> {
    let public_ip = request
        .public_ip
        .trim()
        .parse::<IpAddr>()
        .map_err(|_| JoinError::Invalid("public_ip must be an IP address"))?
        .to_string();
    if request.mesh_port == 0 {
        return Err(JoinError::Invalid(
            "mesh_port must be a UDP port, 1 to 65535",
        ));
    }
    let key = request.wg_public_key.trim();
    if wg_key(key).is_none() {
        return Err(JoinError::Invalid(
            "wg_public_key must be a WireGuard public key: 32 bytes in base64",
        ));
    }
    let mut tx = store.write().await?;
    let digest = agents::digest(&request.token).to_vec();
    let (token_id, Json(roles), expires_at, used_at) =
        sqlx::query_as::<_, (i64, Json<Vec<Role>>, OffsetDateTime, Option<OffsetDateTime>)>(
            "SELECT id, roles, expires_at, used_at FROM join_tokens WHERE digest = $1",
        )
        .bind(digest)
        .fetch_optional(&mut *tx)
        .await?
        .ok_or(JoinError::Gone)?;
    if used_at.is_some() || now >= expires_at {
        return Err(JoinError::Gone);
    }
    let is_node = roles.contains(&Role::Node);
    let host = match request.hostname.trim() {
        "" => "server",
        host => host,
    };
    let machine_id = Some(request.machine_id.as_str()).filter(|m| !m.is_empty());

    let existing = match machine_id {
        Some(machine) => rejoining(&mut tx, machine).await?,
        None => None,
    };
    let (mesh_index, node_index) = place(&mut tx, existing.as_ref(), key, is_node, now).await?;
    let server = Joined {
        host,
        machine_id,
        roles: &roles,
        public_ip: &public_ip,
        mesh_port: request.mesh_port,
        key,
        mesh_index,
        node_index,
    };
    let id = save(&mut tx, existing.map(|e| e.id), &server, now).await?;
    let used = sqlx::query(
        "UPDATE join_tokens SET used_at = $1, server_id = $2 WHERE id = $3 AND used_at IS NULL",
    )
    .bind(now)
    .bind(id)
    .bind(token_id)
    .execute(&mut *tx)
    .await?;
    if used.rows_affected() == 0 {
        return Err(JoinError::Gone);
    }
    let (agent, agent_token) = agents::create(&mut *tx, host, false, now).await?;
    sqlx::query("UPDATE agent_tokens SET server_id = $1, updated_at = $2 WHERE id = $3")
        .bind(id)
        .bind(now)
        .bind(agent.id)
        .execute(&mut *tx)
        .await?;
    let names: Vec<&str> = roles.iter().map(|r| r.as_str()).collect();
    events::record(
        &mut *tx,
        Event {
            action: "server.joined",
            actor: None,
            subject: Some(Subject {
                kind: SubjectType::Server,
                id,
            }),
            details: events::summary(format!("{host} joined as {}", names.join(", "))),
            at: now,
        },
    )
    .await?;
    tx.commit().await?;
    Ok(JoinResult {
        server_id: id,
        agent_token,
        roles: roles.iter().map(|r| wire_role(*r)).collect(),
        mesh_address: address(mesh_index),
        subnet: node_index.map_or_default(subnet),
    })
}

/// A joining server's row.
struct Joined<'a> {
    host: &'a str,
    machine_id: Option<&'a str>,
    roles: &'a [Role],
    public_ip: &'a str,
    mesh_port: u16,
    key: &'a str,
    mesh_index: i64,
    node_index: Option<i64>,
}

/// The live row of the machine `machine`, which joins again. A removed
/// server's row isn't taken back: it keeps the removed server's services and
/// their variables, and its removal may still have to rotate the tunnel
/// secret. It gives up the machine id instead, so the machine joins as a new
/// server, and stays as it was for history.
async fn rejoining(tx: &mut Tx, machine: &str) -> Result<Option<Server>, sqlx::Error> {
    let Some(id) = sqlx::query_scalar::<_, i64>("SELECT id FROM servers WHERE machine_id = $1")
        .bind(machine)
        .fetch_optional(&mut **tx)
        .await?
    else {
        return Ok(None);
    };
    let Some(server) = servers::get(&mut **tx, id).await? else {
        return Ok(None);
    };
    if server.deleted_at.is_none() {
        return Ok(Some(server));
    }
    sqlx::query("UPDATE servers SET machine_id = NULL WHERE id = $1")
        .bind(id)
        .execute(&mut **tx)
        .await?;
    Ok(None)
}

/// The server's mesh index, and its node index when it is a node. A
/// machine joining again keeps its own, but only with the WireGuard key it
/// kept, and only once its agent has stopped reporting: the key is public,
/// and the row holds the server's services and their variables.
async fn place(
    tx: &mut Tx,
    existing: Option<&Server>,
    key: &str,
    is_node: bool,
    now: OffsetDateTime,
) -> Result<(i64, Option<i64>), JoinError> {
    let (mut mesh_index, mut node_index) = (None, None);
    if let Some(server) = existing {
        if server.wg_public_key.as_deref() != Some(key) {
            return Err(JoinError::Taken);
        }
        if server.last_seen_at.is_some() && !ingest::reclaimable(server, now) {
            return Err(JoinError::Reporting);
        }
        (mesh_index, node_index) = (server.mesh_index, server.node_index);
    }
    let mesh_index = match mesh_index {
        Some(n) => n,
        None => lowest_free(used_mesh_indexes(tx).await?, MAX_SERVERS)?,
    };
    let node_index = match (is_node, node_index) {
        (false, _) => None,
        (true, Some(k)) => Some(k),
        (true, None) => Some(lowest_free(used_node_indexes(tx).await?, MAX_NODES)?),
    };
    Ok((mesh_index, node_index))
}

/// Writes the server's row: the one `existing` names, whose old agent
/// tokens die with the old install, or a new one. Returns its id.
async fn save(
    tx: &mut Tx,
    existing: Option<i64>,
    server: &Joined<'_>,
    at: OffsetDateTime,
) -> Result<i64, sqlx::Error> {
    let roles = Json(server.roles);
    if let Some(id) = existing {
        sqlx::query(
            "UPDATE servers SET name = $1, hostname = $2, roles = $3, public_ip = $4,
               mesh_port = $5, wg_public_key = $6, mesh_index = $7, node_index = $8,
               updated_at = $9
             WHERE id = $10",
        )
        .bind(server.host)
        .bind(server.host)
        .bind(roles)
        .bind(server.public_ip)
        .bind(i32::from(server.mesh_port))
        .bind(server.key)
        .bind(server.mesh_index)
        .bind(server.node_index)
        .bind(at)
        .bind(id)
        .execute(&mut **tx)
        .await?;
        sqlx::query(
            "UPDATE agent_tokens SET revoked_at = $1, updated_at = $2
             WHERE server_id = $3 AND revoked_at IS NULL",
        )
        .bind(at)
        .bind(at)
        .bind(id)
        .execute(&mut **tx)
        .await?;
        return Ok(id);
    }
    sqlx::query_scalar::<_, i64>(
        "INSERT INTO servers (name, hostname, machine_id, roles, public_ip, mesh_port,
           mesh_index, node_index, wg_public_key, labels, created_at, updated_at)
         VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, '{}', $10, $11)
         RETURNING id",
    )
    .bind(server.host)
    .bind(server.host)
    .bind(server.machine_id)
    .bind(roles)
    .bind(server.public_ip)
    .bind(i32::from(server.mesh_port))
    .bind(server.mesh_index)
    .bind(server.node_index)
    .bind(server.key)
    .bind(at)
    .bind(at)
    .fetch_one(&mut **tx)
    .await
}

/// The lowest index from 1 to `max` that `used` lacks.
fn lowest_free(used: Vec<i64>, max: i64) -> Result<i64, JoinError> {
    let used: HashSet<i64> = used.into_iter().collect();
    (1..=max).find(|n| !used.contains(n)).ok_or(JoinError::Full)
}

async fn used_mesh_indexes(tx: &mut Tx) -> Result<Vec<i64>, sqlx::Error> {
    sqlx::query_scalar::<_, i64>(
        "SELECT mesh_index FROM servers WHERE deleted_at IS NULL AND mesh_index IS NOT NULL",
    )
    .fetch_all(&mut **tx)
    .await
}

async fn used_node_indexes(tx: &mut Tx) -> Result<Vec<i64>, sqlx::Error> {
    sqlx::query_scalar::<_, i64>(
        "SELECT node_index FROM servers WHERE deleted_at IS NULL AND node_index IS NOT NULL",
    )
    .fetch_all(&mut **tx)
    .await
}

fn wire_role(role: Role) -> WireRole {
    match role {
        Role::Control => WireRole::Control,
        Role::Builder => WireRole::Builder,
        Role::Node => WireRole::Node,
    }
}
