use std::collections::HashSet;
use uuid::Uuid;

use meridian_proto::node::{JoinRequest, JoinResult, tailnet_name};
use sqlx::types::Json;
use time::OffsetDateTime;

use super::{JoinError, MAX_NODES, subnet};
use crate::agents;
use crate::ingest;
use crate::servers::{self, Role, Server};
use crate::store::{Store, Tx};

// A machine id is only the client's word, so a rejoin keeps its node index only from the same Tailscale node.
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

    let (mut existing, former) = match machine_id {
        Some(machine) => rejoining(&mut tx, machine, key).await?,
        None => (None, None),
    };
    if let Some(server) = existing.as_mut() {
        store.presence().overlay(server);
    }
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
    let (agent, agent_token) = agents::create(&mut *tx, host, now).await?;
    sqlx::query("UPDATE agent_tokens SET server_id = $1, updated_at = $2 WHERE id = $3")
        .bind(id)
        .bind(now)
        .bind(agent.id)
        .execute(&mut *tx)
        .await?;
    tx.commit().await?;
    Ok(JoinResult {
        server_id: id,
        agent_token,
        subnet: node_index.map(subnet),
    })
}

struct Joined<'a> {
    host: &'a str,
    machine_id: Option<&'a str>,
    roles: &'a [Role],
    tailnet_name: &'a str,
    key: &'a str,
    node_index: Option<i64>,
}

fn tailscale_id(id: &str) -> bool {
    (1..=64).contains(&id.len()) && id.bytes().all(|b| b.is_ascii_alphanumeric())
}

// A copied container would make the tailnet route both servers' subnets to one machine.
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

// A removed server's row isn't reused, but its node index may come back: Docker can't move a network.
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
