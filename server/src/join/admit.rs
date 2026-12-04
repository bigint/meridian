//! A join: one use of a join token, which adds the server (or takes back
//! its row when the same machine joined before) with its place on the mesh
//! and a new agent token of its own.

use std::collections::HashSet;

use meridian_proto::node::{JoinRequest, JoinResult, Role as WireRole};
use sqlx::types::Json;
use time::OffsetDateTime;

use super::{JoinError, MAX_NODES, MAX_SERVERS, address, subnet};
use crate::agents;
use crate::events::{self, Event, Subject, SubjectType};
use crate::servers::Role;
use crate::store::{Store, Tx};

/// Uses `request`'s token once to add its server. The server gets the
/// lowest free mesh index, and the lowest free node index when it is a
/// node; a machine joining again keeps its indexes, but only with the
/// WireGuard key it kept on disk, since a machine id alone is the client's
/// word.
pub async fn join(
    store: &Store,
    request: &JoinRequest,
    now: OffsetDateTime,
) -> Result<JoinResult, JoinError> {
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
        Some(machine) => {
            sqlx::query_as::<_, Existing>(
                "SELECT id, wg_public_key, mesh_index, node_index,
                   deleted_at IS NOT NULL AS deleted
                 FROM servers WHERE machine_id = $1",
            )
            .bind(machine)
            .fetch_optional(&mut *tx)
            .await?
        }
        None => None,
    };
    let (mesh_index, node_index) =
        place(&mut tx, existing.as_ref(), &request.wg_public_key, is_node).await?;
    let server = Joined {
        host,
        machine_id,
        roles: &roles,
        public_ip: Some(request.public_ip.as_str()).filter(|ip| !ip.is_empty()),
        key: Some(request.wg_public_key.as_str()).filter(|k| !k.is_empty()),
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

/// The server a machine id already names.
#[derive(sqlx::FromRow)]
struct Existing {
    id: i64,
    wg_public_key: Option<String>,
    mesh_index: Option<i64>,
    node_index: Option<i64>,
    deleted: bool,
}

/// A joining server's row.
struct Joined<'a> {
    host: &'a str,
    machine_id: Option<&'a str>,
    roles: &'a [Role],
    public_ip: Option<&'a str>,
    key: Option<&'a str>,
    mesh_index: i64,
    node_index: Option<i64>,
}

/// The server's mesh index, and its node index when it is a node. A
/// machine joining again keeps its own, but only with the WireGuard key it
/// kept; a removed server joins as new, since its old indexes may belong to
/// someone else by now.
async fn place(
    tx: &mut Tx,
    existing: Option<&Existing>,
    key: &str,
    is_node: bool,
) -> Result<(i64, Option<i64>), JoinError> {
    let (mut mesh_index, mut node_index) = (None, None);
    if let Some(server) = existing
        && !server.deleted
    {
        if server.wg_public_key.as_deref() != Some(key) {
            return Err(JoinError::Taken);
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
               wg_public_key = $5, deleted_at = NULL, mesh_index = $6, node_index = $7,
               updated_at = $8
             WHERE id = $9",
        )
        .bind(server.host)
        .bind(server.host)
        .bind(roles)
        .bind(server.public_ip)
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
        "INSERT INTO servers (name, hostname, machine_id, roles, public_ip, mesh_index,
           node_index, wg_public_key, labels, created_at, updated_at)
         VALUES ($1, $2, $3, $4, $5, $6, $7, $8, '{}', $9, $10)
         RETURNING id",
    )
    .bind(server.host)
    .bind(server.host)
    .bind(server.machine_id)
    .bind(roles)
    .bind(server.public_ip)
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
