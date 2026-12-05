//! A join: one use of a join token, which adds the server (or takes back
//! its live row when the same machine joined before) with its node index
//! and a new agent token of its own.

use std::collections::HashSet;
use uuid::Uuid;

use meridian_proto::node::{JoinRequest, JoinResult, tailnet_name};
use sqlx::types::Json;
use time::OffsetDateTime;

use super::{JoinError, MAX_NODES, subnet};
use crate::agents;
use crate::events::{self, Event, Subject, SubjectType};
use crate::ingest;
use crate::servers::{self, Role, Server};
use crate::store::{Store, Tx};

/// Uses `request`'s token once to add its server. A node gets the lowest
/// free node index; a machine joining again keeps its own, but only from
/// the same Tailscale node, since a machine id alone is the client's word,
/// and only once its old agent has gone quiet. One whose server was deleted
/// gets that server's node index back, from that Tailscale node, while it
/// is free. Every other server reaches it at its tailnet name, so the name
/// is checked before the token is spent.
pub async fn join(
    store: &Store,
    request: &JoinRequest,
    now: OffsetDateTime,
) -> Result<JoinResult, JoinError> {
    let tailnet = tailnet_name(&request.tailnet_name).ok_or(JoinError::Invalid(
        "tailnet_name must be the server's MagicDNS name, such as edge-1.example.ts.net",
    ))?;
    let key = request.tailscale_id.trim();
    if !tailscale_id(key) {
        return Err(JoinError::Invalid(
            "tailscale_id must be the server's Tailscale node ID, .Self.ID in tailscale status --json",
        ));
    }
    let mut tx = store.write().await?;
    let digest = agents::digest(&request.token).to_vec();
    let (token_id, Json(roles), expires_at, used_at) =
        sqlx::query_as::<
            _,
            (
                Uuid,
                Json<Vec<Role>>,
                OffsetDateTime,
                Option<OffsetDateTime>,
            ),
        >("SELECT id, roles, expires_at, used_at FROM join_tokens WHERE digest = $1")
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

    let (existing, former) = match machine_id {
        Some(machine) => rejoining(&mut tx, machine, key).await?,
        None => (None, None),
    };
    taken_elsewhere(&mut tx, existing.as_ref(), key).await?;
    let node_index = place(&mut tx, existing.as_ref(), former, key, is_node, now).await?;
    let server = Joined {
        host,
        machine_id,
        roles: &roles,
        tailnet_name: &tailnet,
        key,
        node_index,
    };
    let id = save(&mut tx, existing.map(|e| e.id), &server, now).await?;
    let used = sqlx::query("UPDATE join_tokens SET used_at = $1 WHERE id = $2 AND used_at IS NULL")
        .bind(now)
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
        subnet: node_index.map_or_default(subnet),
    })
}

/// A joining server's row.
struct Joined<'a> {
    host: &'a str,
    machine_id: Option<&'a str>,
    roles: &'a [Role],
    tailnet_name: &'a str,
    /// Its Tailscale node ID.
    key: &'a str,
    node_index: Option<i64>,
}

/// Whether `id` looks like a Tailscale stable node ID, such as
/// `nXXXXXXXXX11CNTRL`: ASCII letters and digits, 1 to 64 of them.
fn tailscale_id(id: &str) -> bool {
    (1..=64).contains(&id.len()) && id.bytes().all(|b| b.is_ascii_alphanumeric())
}

/// Refuses a join from a Tailscale node another live server already is,
/// such as a copied container: the tailnet would route both servers'
/// subnets to one machine. The machine's own live row, `existing`, is no
/// other server.
async fn taken_elsewhere(
    tx: &mut Tx,
    existing: Option<&Server>,
    key: &str,
) -> Result<(), JoinError> {
    let other = sqlx::query_scalar::<_, Uuid>(
        "SELECT id FROM servers WHERE deleted_at IS NULL AND tailscale_id = $1",
    )
    .bind(key)
    .fetch_optional(&mut **tx)
    .await?;
    match other {
        Some(id) if existing.is_none_or(|e| e.id != id) => Err(JoinError::Taken),
        _ => Ok(()),
    }
}

/// What Meridian holds of the machine `machine`, which joins again from
/// Tailscale node `key`: its live row, or the node index its deleted server gave up. A
/// removed server's row isn't taken back: it keeps the removed server's
/// services and their variables, and its removal may still have to rotate
/// the tunnel secret. It gives up the machine id and the node index it
/// remembered instead, so the machine joins as a new server, and stays as
/// it was for history. The machine may take that node index back, when it
/// joins from the Tailscale node that server was: the units' network it
/// kept is on the index's subnet, and Docker can't move a network.
async fn rejoining(
    tx: &mut Tx,
    machine: &str,
    key: &str,
) -> Result<(Option<Server>, Option<i64>), sqlx::Error> {
    let Some((id, deleted, tailscale_id, former)) =
        sqlx::query_as::<_, (Uuid, bool, Option<String>, Option<i64>)>(
            "SELECT id, deleted_at IS NOT NULL, tailscale_id, former_node_index
               FROM servers WHERE machine_id = $1",
        )
        .bind(machine)
        .fetch_optional(&mut **tx)
        .await?
    else {
        return Ok((None, None));
    };
    if !deleted {
        return Ok((servers::get(&mut **tx, id).await?, None));
    }
    sqlx::query("UPDATE servers SET machine_id = NULL, former_node_index = NULL WHERE id = $1")
        .bind(id)
        .execute(&mut **tx)
        .await?;
    let former = former.filter(|_| tailscale_id.as_deref() == Some(key));
    Ok((None, former))
}

/// The server's node index when it is a node. A machine joining again
/// keeps its own, but only from the Tailscale node it was, and only once
/// its agent has stopped reporting: the row holds the server's services and
/// their variables. One whose
/// server was deleted gets back `former`, the node index that server gave
/// up, unless another node took it meanwhile.
async fn place(
    tx: &mut Tx,
    existing: Option<&Server>,
    former: Option<i64>,
    key: &str,
    is_node: bool,
    now: OffsetDateTime,
) -> Result<Option<i64>, JoinError> {
    let mut node_index = None;
    if let Some(server) = existing {
        if server.tailscale_id.as_deref() != Some(key) {
            return Err(JoinError::Taken);
        }
        if server.last_seen_at.is_some() && !ingest::reclaimable(server, now) {
            return Err(JoinError::Reporting);
        }
        node_index = server.node_index;
    }
    let node_index = match (is_node, node_index) {
        (false, _) => None,
        (true, Some(k)) => Some(k),
        (true, None) => {
            let used = used_node_indexes(tx).await?;
            match former.filter(|k| !used.contains(k)) {
                Some(k) => Some(k),
                None => Some(lowest_free(used, MAX_NODES)?),
            }
        }
    };
    Ok(node_index)
}

/// Writes the server's row: the one `existing` names, whose old agent
/// tokens die with the old install, or a new one. Returns its id.
async fn save(
    tx: &mut Tx,
    existing: Option<Uuid>,
    server: &Joined<'_>,
    at: OffsetDateTime,
) -> Result<Uuid, sqlx::Error> {
    let roles = Json(server.roles);
    if let Some(id) = existing {
        sqlx::query(
            "UPDATE servers SET name = $1, hostname = $2, roles = $3, tailnet_name = $4,
               tailscale_id = $5, node_index = $6, updated_at = $7
             WHERE id = $8",
        )
        .bind(server.host)
        .bind(server.host)
        .bind(roles)
        .bind(server.tailnet_name)
        .bind(server.key)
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
    sqlx::query_scalar::<_, Uuid>(
        "INSERT INTO servers (name, hostname, machine_id, roles, tailnet_name,
           node_index, tailscale_id, labels, created_at, updated_at)
         VALUES ($1, $2, $3, $4, $5, $6, $7, '{}', $8, $9)
         RETURNING id",
    )
    .bind(server.host)
    .bind(server.host)
    .bind(server.machine_id)
    .bind(roles)
    .bind(server.tailnet_name)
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

async fn used_node_indexes(tx: &mut Tx) -> Result<Vec<i64>, sqlx::Error> {
    sqlx::query_scalar::<_, i64>(
        "SELECT node_index FROM servers WHERE deleted_at IS NULL AND node_index IS NOT NULL",
    )
    .fetch_all(&mut **tx)
    .await
}
