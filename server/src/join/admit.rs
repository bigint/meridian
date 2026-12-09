use std::collections::HashSet;
use uuid::Uuid;

use std::net::Ipv4Addr;

use meridian_proto::node::network::{self, Identity};
use meridian_proto::node::{JoinRequest, JoinResult, Placed};
use sqlx::types::Json;
use time::OffsetDateTime;

use super::{JoinError, MAX_NODES, subnet};
use crate::agents;
use crate::ingest;
use crate::servers::{self, Role, Server};
use crate::store::{Store, Tx};

// A machine id is only the client's word, so a rejoin keeps its node index only with the same key.
pub async fn join(
    store: &Store,
    request: &JoinRequest,
    now: OffsetDateTime,
) -> Result<JoinResult, JoinError> {
    let (key, private_address) = identity(&request.identity)?;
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
        Some(machine) => rejoining(&mut tx, machine, &key).await?,
        None => (None, None),
    };
    if let Some(server) = existing.as_mut() {
        store.presence().overlay(server);
    }
    taken_elsewhere(&mut tx, existing.as_ref(), &key).await?;
    let others = others(&mut tx, existing.as_ref().map(|e| e.id)).await?;
    on_the_network(private_address, serves(&roles), true, &others)?;
    let node_index = place(&mut tx, existing.as_ref(), former, &key, is_node, now).await?;
    let server = Joined {
        host,
        machine_id,
        roles: &roles,
        key: &key,
        private_address: private_address.map(|ip| ip.to_string()),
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

fn identity(identity: &Identity) -> Result<(String, Option<Ipv4Addr>), JoinError> {
    let key = network::key(&identity.key).ok_or(JoinError::Invalid(
        "identity.key must be the SHA-256, in hex, of a secret this server keeps",
    ))?;
    let private_address = identity
        .private_address
        .map(|ip| {
            network::private_address(ip).ok_or(JoinError::Invalid(
                "identity.private_address must be this server's address on your private network, outside 10.0.0.0/8",
            ))
        })
        .transpose()?;
    Ok((key, private_address))
}

fn serves(roles: &[Role]) -> bool {
    roles
        .iter()
        .any(|r| matches!(r, Role::Builder | Role::Node))
}

#[derive(Debug, Clone, PartialEq, Eq)]
struct Other {
    name: String,
    serves: bool,
    private_address: Option<Ipv4Addr>,
}

async fn others(tx: &mut Tx, except: Option<Uuid>) -> Result<Vec<Other>, sqlx::Error> {
    let rows = sqlx::query_as::<_, (Uuid, String, Json<Vec<Role>>, Option<String>)>(
        "SELECT id, name, roles, private_address FROM servers WHERE deleted_at IS NULL",
    )
    .fetch_all(&mut **tx)
    .await?;
    Ok(rows
        .into_iter()
        .filter(|(id, ..)| Some(*id) != except)
        .map(|(_, name, Json(roles), private_address)| Other {
            name,
            serves: serves(&roles),
            private_address: private_address.and_then(|ip| ip.parse().ok()),
        })
        .collect())
}

/// Once there are two builders or nodes, each needs a private address. A server `joining` waits
/// for every other to have one; one already joined (upgrading from the mesh) sets its own first.
fn on_the_network(
    address: Option<Ipv4Addr>,
    serves: bool,
    joining: bool,
    others: &[Other],
) -> Result<(), JoinError> {
    if let Some(ip) = address
        && others.iter().any(|o| o.private_address == Some(ip))
    {
        return Err(JoinError::Alone(format!(
            "another server already has the private address {ip}"
        )));
    }
    if !serves {
        return Ok(());
    }
    let serving: Vec<&Other> = others.iter().filter(|o| o.serves).collect();
    if serving.is_empty() {
        return Ok(());
    }
    if address.is_none() {
        return Err(JoinError::Alone(
            "builders and nodes reach one another over a private network of yours: run the installer with --private-address, this server's address on it".to_owned(),
        ));
    }
    if joining && let Some(o) = serving.iter().find(|o| o.private_address.is_none()) {
        return Err(JoinError::Alone(format!(
            "{} has no private address yet: run its installer again with --private-address, its address on the private network, then this one",
            o.name
        )));
    }
    Ok(())
}

struct Joined<'a> {
    host: &'a str,
    machine_id: Option<&'a str>,
    roles: &'a [Role],
    key: &'a str,
    private_address: Option<String>,
    node_index: Option<i64>,
}

// A copied machine would have two servers claim one identity.
async fn taken_elsewhere(
    tx: &mut Tx,
    existing: Option<&Server>,
    key: &str,
) -> Result<(), JoinError> {
    let other = sqlx::query_scalar::<_, Uuid>(
        "SELECT id FROM servers WHERE deleted_at IS NULL AND server_key = $1",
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
    let Some((id, deleted, server_key, former)) =
        sqlx::query_as::<_, (Uuid, bool, Option<String>, Option<i64>)>(
            "SELECT id, deleted_at IS NOT NULL, server_key, former_node_index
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
    let former = former.filter(|_| server_key.as_deref() == Some(key));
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
        if server.key.as_deref() != Some(key) {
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
            "UPDATE servers SET name = $1, hostname = $2, roles = $3, server_key = $4,
               private_address = $5, node_index = $6, updated_at = $7
             WHERE id = $8",
        )
        .bind(server.host)
        .bind(server.host)
        .bind(roles)
        .bind(server.key)
        .bind(&server.private_address)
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
        "INSERT INTO servers (name, hostname, machine_id, roles, server_key, private_address,
           node_index, labels, created_at, updated_at)
         VALUES ($1, $2, $3, $4, $5, $6, $7, '{}', $8, $9)
         RETURNING id",
    )
    .bind(server.host)
    .bind(server.host)
    .bind(server.machine_id)
    .bind(roles)
    .bind(server.key)
    .bind(&server.private_address)
    .bind(server.node_index)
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

/// A joined server's key and private address, sent on every install.
pub async fn enter(
    store: &Store,
    server: &Server,
    identity: &Identity,
    now: OffsetDateTime,
) -> Result<Placed, JoinError> {
    let (key, private_address) = self::identity(identity)?;
    let mut tx = store.write().await?;
    taken_elsewhere(&mut tx, Some(server), &key).await?;
    let roles = sqlx::query_scalar::<_, Json<Vec<Role>>>(
        "SELECT roles FROM servers WHERE id = $1 AND deleted_at IS NULL FOR UPDATE",
    )
    .bind(server.id)
    .fetch_optional(&mut *tx)
    .await?
    .ok_or(JoinError::NotFound)?;
    let others = others(&mut tx, Some(server.id)).await?;
    on_the_network(private_address, serves(&roles), false, &others)?;
    sqlx::query(
        "UPDATE servers SET server_key = $1, private_address = $2, updated_at = $3
         WHERE id = $4 AND (server_key, private_address) IS DISTINCT FROM ($1, $2)",
    )
    .bind(&key)
    .bind(private_address.map(|ip| ip.to_string()))
    .bind(now)
    .bind(server.id)
    .execute(&mut *tx)
    .await?;
    tx.commit().await?;
    Ok(Placed {
        server: server.id,
        subnet: server.node_index.map(subnet),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn node(name: &str, ip: Option<&str>) -> Other {
        Other {
            name: name.to_owned(),
            serves: true,
            private_address: ip.map(|ip| ip.parse().unwrap()),
        }
    }

    fn ip(text: &str) -> Option<Ipv4Addr> {
        text.parse().ok()
    }

    #[test]
    fn the_first_server_runs_alone() {
        assert!(on_the_network(None, true, true, &[]).is_ok());
    }

    #[test]
    fn a_second_server_needs_a_private_address() {
        let others = [node("one", Some("100.64.0.1"))];
        assert!(matches!(
            on_the_network(None, true, true, &others),
            Err(JoinError::Alone(_))
        ));
        assert!(on_the_network(ip("100.64.0.2"), true, true, &others).is_ok());
    }

    #[test]
    fn joining_waits_for_every_other_server_to_have_one() {
        let others = [node("one", None)];
        assert!(on_the_network(ip("100.64.0.2"), true, true, &others).is_err());
    }

    #[test]
    fn a_joined_server_says_its_own_first() {
        let others = [node("one", None)];
        assert!(on_the_network(ip("100.64.0.2"), true, false, &others).is_ok());
        assert!(on_the_network(None, true, false, &others).is_err());
    }

    #[test]
    fn a_control_server_alone_needs_none() {
        let others = [node("one", Some("100.64.0.1"))];
        assert!(on_the_network(None, false, true, &others).is_ok());
    }

    #[test]
    fn no_two_servers_share_an_address() {
        let others = [node("one", Some("100.64.0.1"))];
        assert!(on_the_network(ip("100.64.0.1"), true, true, &others).is_err());
    }
}
