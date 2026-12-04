//! Which server a snapshot speaks for, and recording it there.
//!
//! A snapshot finds its server in this order: the token's own server, the
//! server with its machine id, then an unclaimed server it matches (made on
//! a page before its agent ran), else a new one. A machine rebuilt under a
//! new machine id takes back its old row once that row has been silent long
//! enough. A token bound to one server can't report for another, and a
//! fleet token can't report for a server with a token of its own.

use sqlx::PgConnection;
use sqlx::types::Json;
use time::OffsetDateTime;

use super::snapshot::Snapshot;
use super::{is_ip, placements, reclaimable, stale};
use crate::agents::{self, AgentToken, AgentTokenError};
use crate::servers::{self, Server};
use crate::store::Store;

const BOUND_ELSEWHERE: &str =
    "This token belongs to another server. Give each server its own token, or use a fleet token";
const OWN_TOKEN: &str =
    "This server has a token of its own. Use that token, or revoke it to report with a fleet token";

#[derive(Debug, thiserror::Error)]
pub enum IngestError {
    /// The snapshot is turned away; the agent already had its 202.
    #[error("{0}")]
    Rejected(String),
    #[error("apply snapshot: no such token")]
    NoToken,
    #[error("apply snapshot")]
    Store(#[from] sqlx::Error),
    #[error("apply snapshot")]
    AgentToken(#[from] AgentTokenError),
}

/// The token problems a snapshot is refused with in the request, so the
/// agent hears them.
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
    // The token as it stands now: a snapshot applied since may have bound
    // it.
    let token = agents::get(&mut *db, token.id)
        .await?
        .unwrap_or_else(|| token.clone());
    if bound_elsewhere(&mut db, &token, &snapshot.machine_id, now).await? {
        return Ok(vec![BOUND_ELSEWHERE.to_owned()]);
    }
    let Some(server) = by_machine_id(&mut db, &snapshot.machine_id).await? else {
        return Ok(Vec::new());
    };
    if !speaks_for(&mut db, server.id, &token).await? {
        return Ok(vec![OWN_TOKEN.to_owned()]);
    }
    Ok(Vec::new())
}

/// Finds or claims the snapshot's server and records what it runs, in one
/// write transaction. Says whether pages would now draw anything
/// differently.
pub async fn apply(
    store: &Store,
    snapshot: &Snapshot,
    token_id: i64,
    now: OffsetDateTime,
) -> Result<bool, IngestError> {
    let mut tx = store.write().await?;
    let token = agents::get(&mut *tx, token_id)
        .await?
        .ok_or(IngestError::NoToken)?;
    agents::touch(&mut *tx, &token, now).await?;
    let server = claim(&mut tx, snapshot, &token, now).await?;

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
        sqlx::query(
            "UPDATE servers SET collect_health = $1, collect_reported_at = $2 WHERE id = $3",
        )
        .bind(collect)
        .bind(now)
        .bind(server.id)
        .execute(&mut *tx)
        .await?;
    }
    let placements_changed = placements::record(&mut tx, snapshot, server.id).await?;
    tx.commit().await?;
    Ok(placements_changed || server_changed || was_quiet)
}

/// The server this snapshot speaks for, made if there is none.
async fn claim(
    db: &mut PgConnection,
    snapshot: &Snapshot,
    token: &AgentToken,
    now: OffsetDateTime,
) -> Result<Server, IngestError> {
    let machine = snapshot.machine_id.as_str();
    if bound_elsewhere(db, token, machine, now).await? {
        return Err(IngestError::Rejected(
            "This token belongs to another server".to_owned(),
        ));
    }
    let found = find(db, snapshot, token, now).await?;
    let mut server = if let Some(server) = found {
        server
    } else {
        create(db, snapshot, now).await?
    };

    // A rebuild that reported before the old machine had been silent long
    // enough made a row of its own. Once it has, that row moves onto the
    // old one, which has the services.
    if server.machine_id.as_deref() == Some(machine)
        && !has_services(db, server.id).await?
        && let Some(old) = reclaimable_named(db, snapshot, token, now).await?
    {
        server = old;
    }

    if !speaks_for(db, server.id, token).await? {
        return Err(IngestError::Rejected(
            "This server has a token of its own".to_owned(),
        ));
    }
    release_machine_id(db, machine, server.id, now).await?;
    if !token.fleet && token.server_id != Some(server.id) {
        sqlx::query("UPDATE agent_tokens SET server_id = $1, updated_at = $2 WHERE id = $3")
            .bind(server.id)
            .bind(now)
            .bind(token.id)
            .execute(&mut *db)
            .await?;
    }
    Ok(server)
}

/// A new server for the snapshot, named by its host.
async fn create(
    db: &mut PgConnection,
    snapshot: &Snapshot,
    now: OffsetDateTime,
) -> Result<Server, sqlx::Error> {
    let id = sqlx::query_scalar::<_, i64>(
        "INSERT INTO servers (name, hostname, labels, created_at, updated_at)
         VALUES ($1, $2, '{}', $3, $4) RETURNING id",
    )
    .bind(&snapshot.hostname)
    .bind(&snapshot.hostname)
    .bind(now)
    .bind(now)
    .fetch_one(&mut *db)
    .await?;
    servers::get(&mut *db, id)
        .await?
        .ok_or(sqlx::Error::RowNotFound)
}

/// The token's server, else the server with this machine id, else an
/// unclaimed one.
async fn find(
    db: &mut PgConnection,
    snapshot: &Snapshot,
    token: &AgentToken,
    now: OffsetDateTime,
) -> Result<Option<Server>, IngestError> {
    if let Some(id) = token.server_id
        && let Some(server) = servers::get(&mut *db, id).await?
    {
        return Ok(Some(server));
    }
    if let Some(server) = by_machine_id(db, &snapshot.machine_id).await? {
        return Ok(Some(server));
    }
    unclaimed(db, snapshot, token, now).await
}

/// An unclaimed server (no machine id yet) with exactly this hostname, then
/// this name; then a silent server with services known by this host; then
/// the one unclaimed server whose name shares the host's first DNS label.
async fn unclaimed(
    db: &mut PgConnection,
    snapshot: &Snapshot,
    token: &AgentToken,
    now: OffsetDateTime,
) -> Result<Option<Server>, IngestError> {
    let host = snapshot.hostname.as_str();
    let by_host = sqlx::query_scalar::<_, i64>(
        "SELECT id FROM servers WHERE machine_id IS NULL AND hostname = $1 ORDER BY id LIMIT 1",
    )
    .bind(host)
    .fetch_optional(&mut *db)
    .await?;
    let by_name =
        match by_host {
            Some(id) => Some(id),
            None => sqlx::query_scalar::<_, i64>(
                "SELECT id FROM servers WHERE machine_id IS NULL AND name = $1 ORDER BY id LIMIT 1",
            )
            .bind(host)
            .fetch_optional(&mut *db)
            .await?,
        };
    if let Some(id) = by_name {
        return Ok(servers::get(&mut *db, id).await?);
    }
    if let Some(server) = reclaimable_named(db, snapshot, token, now).await? {
        return Ok(Some(server));
    }
    if is_ip(host) {
        return Ok(None);
    }
    let candidates = sqlx::query_as::<_, (i64, String, String)>(
        "SELECT id, name, hostname FROM servers WHERE machine_id IS NULL ORDER BY id",
    )
    .fetch_all(&mut *db)
    .await?;
    let label = first_label(host);
    let mut matches = candidates.into_iter().filter(|(_, name, hostname)| {
        [hostname, name]
            .into_iter()
            .any(|name| !is_ip(name) && first_label(name) == label)
    });
    match (matches.next(), matches.next()) {
        (Some((only, _, _)), None) => Ok(servers::get(&mut *db, only).await?),
        _ => Ok(None),
    }
}

/// "web-1" for "web-1.example.com".
fn first_label(host: &str) -> &str {
    host.split('.').next().unwrap_or(host)
}

/// A server with services on it, known by exactly this host (hostname
/// first, then name), whose agent has gone silent and that this token may
/// speak for: a rebuilt machine takes it back.
async fn reclaimable_named(
    db: &mut PgConnection,
    snapshot: &Snapshot,
    token: &AgentToken,
    now: OffsetDateTime,
) -> Result<Option<Server>, IngestError> {
    let host = snapshot.hostname.as_str();
    let ids = sqlx::query_as::<_, (i64, bool)>(
        "SELECT id, hostname = $1 AS by_hostname FROM servers
           WHERE (hostname = $1 OR name = $1) AND machine_id IS NOT NULL AND machine_id != $2
             AND EXISTS (SELECT 1 FROM services WHERE services.server_id = servers.id)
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
        if reclaimable(&server, now) && speaks_for(db, server.id, token).await? {
            return Ok(Some(server));
        }
    }
    Ok(None)
}

/// Whether the token is bound to another machine that may still be alive.
/// Once its server is reclaimable, the token's new machine (a rebuild,
/// booted with the same secret) takes the server back.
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

/// Whether `token` may report for server `id`: a server with a token of its
/// own is spoken for by that token only, since a fleet token is one secret
/// on many machines.
async fn speaks_for(
    db: &mut PgConnection,
    id: i64,
    token: &AgentToken,
) -> Result<bool, IngestError> {
    if !token.fleet {
        return Ok(true);
    }
    let own = sqlx::query_scalar::<_, i64>(
        "SELECT COUNT(*) FROM agent_tokens WHERE server_id = $1 AND revoked_at IS NULL",
    )
    .bind(id)
    .fetch_one(&mut *db)
    .await?;
    Ok(own == 0)
}

/// Deletes the rows this machine made under its id that have no services,
/// since machine ids are unique and it now reports as `server`.
async fn release_machine_id(
    db: &mut PgConnection,
    machine: &str,
    server: i64,
    now: OffsetDateTime,
) -> Result<(), IngestError> {
    let others = sqlx::query_as::<_, (i64, String)>(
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

async fn has_services(db: &mut PgConnection, server: i64) -> Result<bool, sqlx::Error> {
    sqlx::query_scalar::<_, bool>("SELECT EXISTS (SELECT 1 FROM services WHERE server_id = $1)")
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
    let id = sqlx::query_scalar::<_, i64>("SELECT id FROM servers WHERE machine_id = $1")
        .bind(machine)
        .fetch_optional(&mut *db)
        .await?;
    match id {
        Some(id) => servers::get(db, id).await,
        None => Ok(None),
    }
}
