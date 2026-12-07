//! A token bound to one server can't report for another; a removed server stays removed until it joins again.

use sqlx::PgConnection;
use sqlx::types::Json;
use time::OffsetDateTime;
use uuid::Uuid;

use super::snapshot::Snapshot;
use super::{placements, reclaimable, stale};
use crate::agents::{self, AgentToken, AgentTokenError};
use crate::join::{self, JoinError};
use crate::servers::{self, Server};
use crate::store::Store;

const BOUND_ELSEWHERE: &str =
    "This token belongs to another server. Each server reports with its own token";
const OWN_TOKEN: &str = "This server has a token of its own. Report with that token";
const NO_SERVER: &str =
    "This token's server is gone. Join this server again from Servers, Add server";
const REVOKED: &str = "This token was revoked";
const REMOVED: &str = "This server was removed from Meridian";

#[derive(Debug, thiserror::Error)]
pub enum IngestError {
    #[error("{0}")]
    Rejected(String),
    #[error("apply snapshot: no such token")]
    NoToken,
    #[error("apply snapshot")]
    Store(#[from] sqlx::Error),
    #[error("apply snapshot")]
    AgentToken(#[from] AgentTokenError),
    #[error("apply snapshot")]
    Join(#[from] JoinError),
}

/// Refused in the request, so the agent hears them.
pub async fn check(
    store: &Store,
    snapshot: &Snapshot,
    token: &AgentToken,
) -> Result<Vec<String>, IngestError> {
    if snapshot.machine_id.is_empty() {
        return Ok(Vec::new());
    }
    let mut db = store.read().acquire().await?;
    let now = crate::store::now();
    // As it stands now: a snapshot applied since may have bound it.
    let token = agents::get(&mut *db, token.id)
        .await?
        .unwrap_or_else(|| token.clone());
    if token.revoked_at.is_some() {
        return Ok(vec![REVOKED.to_owned()]);
    }
    if bound_elsewhere(&mut db, &token, &snapshot.machine_id, now).await? {
        return Ok(vec![BOUND_ELSEWHERE.to_owned()]);
    }
    let Some(server) = by_machine_id(&mut db, &snapshot.machine_id).await? else {
        return Ok(Vec::new());
    };
    if server.deleted_at.is_some() {
        return Ok(vec![REMOVED.to_owned()]);
    }
    if !speaks_for(&mut db, &server, &token, now).await? {
        return Ok(vec![OWN_TOKEN.to_owned()]);
    }
    Ok(Vec::new())
}

pub async fn apply(
    store: &Store,
    snapshot: &Snapshot,
    token_id: Uuid,
) -> Result<bool, IngestError> {
    let mut tx = store.write().await?;
    // Taken once the write lock is held, so `last_seen_at` never lags a commit that waited for it.
    let now = crate::store::now();
    let token = agents::get(&mut *tx, token_id)
        .await?
        .ok_or(IngestError::NoToken)?;
    if token.revoked_at.is_some() {
        return Err(IngestError::Rejected(REVOKED.to_owned()));
    }
    agents::touch(&mut *tx, &token, now).await?;
    let (server, took_over) = claim(&mut tx, snapshot, &token, now).await?;

    let was_quiet = server.last_seen_at.is_none() || stale(&server, now);
    let machine_id = Some(snapshot.machine_id.as_str()).filter(|m| !m.is_empty());
    let labels = snapshot.label_map();
    let agent_version = Some(snapshot.agent_version.as_str());
    let (latitude, longitude) = snapshot
        .location()
        .map_or((server.latitude, server.longitude), |(lat, lng)| {
            (Some(lat), Some(lng))
        });
    let server_changed = server.machine_id.as_deref() != machine_id
        || server.labels.0 != labels
        || server.agent_version.as_deref() != agent_version
        || server.interval_seconds != snapshot.interval
        || server.latitude != latitude
        || server.longitude != longitude;
    let labels = Json(labels);
    sqlx::query(
        "UPDATE servers SET machine_id = $1, labels = $2, agent_version = $3, interval_seconds = $4,
           latitude = $5, longitude = $6, last_seen_at = $7, updated_at = $8
         WHERE id = $9",
    )
    .bind(machine_id)
    .bind(labels)
    .bind(agent_version)
    .bind(snapshot.interval)
    .bind(latitude)
    .bind(longitude)
    .bind(now)
    .bind(now)
    .bind(server.id)
    .execute(&mut *tx)
    .await?;
    if let Some(free) = snapshot.memory_free {
        sqlx::query("UPDATE servers SET memory_free = $1 WHERE id = $2")
            .bind(free)
            .bind(server.id)
            .execute(&mut *tx)
            .await?;
    }
    if let Some(collect) = &snapshot.collect {
        sqlx::query("UPDATE servers SET collect_health = $1 WHERE id = $2")
            .bind(Json(collect))
            .bind(server.id)
            .execute(&mut *tx)
            .await?;
    }
    let placements_changed = placements::record(&mut tx, snapshot, server.id).await?;
    tx.commit().await?;
    Ok(placements_changed || server_changed || was_quiet || took_over)
}

async fn claim(
    db: &mut PgConnection,
    snapshot: &Snapshot,
    token: &AgentToken,
    now: OffsetDateTime,
) -> Result<(Server, bool), IngestError> {
    let machine = snapshot.machine_id.as_str();
    if bound_elsewhere(db, token, machine, now).await? {
        return Err(IngestError::Rejected(
            "This token belongs to another server".to_owned(),
        ));
    }
    let server = match token.server_id {
        Some(id) => servers::get(&mut *db, id).await?,
        None => None,
    }
    .ok_or_else(|| IngestError::Rejected(NO_SERVER.to_owned()))?;
    if server.deleted_at.is_some() {
        return Err(IngestError::Rejected(REMOVED.to_owned()));
    }

    // A rebuild joins with a new machine id; once the old one is silent long enough, a live node takes it over.
    let mut took_over = false;
    if server.machine_id.as_deref() == Some(machine)
        && server.is_live_node()
        && let Some(old) = reclaimable_named(db, snapshot, token, now).await?
    {
        take_over(db, &old, &server, now).await?;
        took_over = true;
    }

    release_machine_id(db, machine, server.id, now).await?;
    Ok((server, took_over))
}

/// Removes `old` as the Servers page does, so its node index and agent tokens go.
async fn take_over(
    db: &mut PgConnection,
    old: &Server,
    new: &Server,
    now: OffsetDateTime,
) -> Result<(), IngestError> {
    sqlx::query(
        "INSERT INTO service_nodes (service_id, server_id)
         SELECT service_id, $1 FROM service_nodes WHERE server_id = $2
         ON CONFLICT DO NOTHING",
    )
    .bind(new.id)
    .bind(old.id)
    .execute(&mut *db)
    .await?;
    sqlx::query(
        "UPDATE deployments SET nodes = array_replace(nodes, $2, $1)
         WHERE status IN ('deploying', 'active') AND $2 = ANY(nodes)",
    )
    .bind(new.id)
    .bind(old.id)
    .execute(&mut *db)
    .await?;
    join::delete(db, old.id, now).await?;
    Ok(())
}

/// Only a node: a builder or control server sharing a hostname is never taken.
async fn reclaimable_named(
    db: &mut PgConnection,
    snapshot: &Snapshot,
    token: &AgentToken,
    now: OffsetDateTime,
) -> Result<Option<Server>, IngestError> {
    let host = snapshot.hostname.as_str();
    let ids = sqlx::query_as::<_, (Uuid, bool)>(
        "SELECT id, hostname = $1 AS by_hostname FROM servers
           WHERE (hostname = $1 OR name = $1) AND machine_id IS NOT NULL AND machine_id != $2
             AND deleted_at IS NULL AND node_index IS NOT NULL
           ORDER BY id",
    )
    .bind(host)
    .bind(&snapshot.machine_id)
    .fetch_all(&mut *db)
    .await?;
    let (first, rest): (Vec<_>, Vec<_>) =
        ids.into_iter().partition(|(_, by_hostname)| *by_hostname);
    for (id, _) in first.into_iter().chain(rest) {
        let Some(server) = servers::get(&mut *db, id).await? else {
            continue;
        };
        if reclaimable(&server, now) && speaks_for(db, &server, token, now).await? {
            return Ok(Some(server));
        }
    }
    Ok(None)
}

/// Once its server is reclaimable, the token's new machine (a rebuild with the same secret) takes it back.
async fn bound_elsewhere(
    db: &mut PgConnection,
    token: &AgentToken,
    machine: &str,
    now: OffsetDateTime,
) -> Result<bool, IngestError> {
    let Some(id) = token.server_id else {
        return Ok(false);
    };
    let Some(bound) = servers::get(&mut *db, id).await? else {
        return Ok(false);
    };
    Ok(bound
        .machine_id
        .as_deref()
        .is_some_and(|m| !m.is_empty() && m != machine)
        && !reclaimable(&bound, now))
}

/// A token older than the server's silence belongs to another live machine, so it never takes one with a token of its own.
async fn speaks_for(
    db: &mut PgConnection,
    server: &Server,
    token: &AgentToken,
    now: OffsetDateTime,
) -> Result<bool, IngestError> {
    if token.server_id == Some(server.id) {
        return Ok(true);
    }
    let others = sqlx::query_scalar::<_, i64>(
        "SELECT COUNT(*) FROM agent_tokens WHERE server_id = $1 AND revoked_at IS NULL AND id <> $2",
    )
    .bind(server.id)
    .bind(token.id)
    .fetch_one(&mut *db)
    .await?;
    if others == 0 {
        return Ok(true);
    }
    Ok(reclaimable(server, now)
        && server
            .last_seen_at
            .is_some_and(|seen| token.created_at > seen))
}

/// Machine ids are unique, and it now reports as `server`.
async fn release_machine_id(
    db: &mut PgConnection,
    machine: &str,
    server: Uuid,
    now: OffsetDateTime,
) -> Result<(), IngestError> {
    let others = sqlx::query_as::<_, (Uuid, String)>(
        "SELECT id, name FROM servers WHERE machine_id = $1 AND id != $2",
    )
    .bind(machine)
    .bind(server)
    .fetch_all(&mut *db)
    .await?;
    for (other, name) in others {
        if has_services(db, other).await? {
            return Err(IngestError::Rejected(format!(
                "This machine already reports as {name}"
            )));
        }
        sqlx::query("DELETE FROM placements WHERE server_id = $1")
            .bind(other)
            .execute(&mut *db)
            .await?;
        sqlx::query(
            "UPDATE agent_tokens SET server_id = NULL, updated_at = $1 WHERE server_id = $2",
        )
        .bind(now)
        .bind(other)
        .execute(&mut *db)
        .await?;
        sqlx::query("DELETE FROM servers WHERE id = $1")
            .bind(other)
            .execute(&mut *db)
            .await?;
    }
    Ok(())
}

async fn has_services(db: &mut PgConnection, server: Uuid) -> Result<bool, sqlx::Error> {
    sqlx::query_scalar::<_, bool>(
        "SELECT EXISTS (SELECT 1 FROM service_nodes WHERE server_id = $1)",
    )
    .bind(server)
    .fetch_one(db)
    .await
}

async fn by_machine_id(
    db: &mut PgConnection,
    machine: &str,
) -> Result<Option<Server>, sqlx::Error> {
    if machine.is_empty() {
        return Ok(None);
    }
    let id = sqlx::query_scalar::<_, Uuid>("SELECT id FROM servers WHERE machine_id = $1")
        .bind(machine)
        .fetch_optional(&mut *db)
        .await?;
    match id {
        Some(id) => servers::get(db, id).await,
        None => Ok(None),
    }
}
