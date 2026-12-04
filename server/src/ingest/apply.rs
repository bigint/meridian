//! Which server a snapshot speaks for, and recording it there.
//!
//! A snapshot finds its server in this order: the token's own server, the
//! server with its machine id, then an unclaimed server it matches (made on
//! a page before its agent ran), else a new one. A machine rebuilt under a
//! new machine id joins the mesh as a new server; once the old one has been
//! silent long enough, what was its moves to the new one and the old one is
//! removed (see [`take_over`]). A token bound to one server can't report
//! for another, and no other token can report for a server with a token of
//! its own (see [`speaks_for`]). A removed server stays removed: its
//! snapshots are refused until it joins again.

use sqlx::PgConnection;
use sqlx::types::Json;
use time::OffsetDateTime;

use super::snapshot::Snapshot;
use super::{is_ip, placements, reclaimable, stale};
use crate::agents::{self, AgentToken, AgentTokenError};
use crate::events::{self, Event, EventError, Subject, SubjectType};
use crate::join::{self, JoinError};
use crate::servers::{self, Server};
use crate::store::Store;

const BOUND_ELSEWHERE: &str =
    "This token belongs to another server. Give each server its own token, or use a fleet token";
const OWN_TOKEN: &str =
    "This server has a token of its own. Use that token, or revoke it to report with a fleet token";
const REVOKED: &str = "This token was revoked";
const REMOVED: &str = "This server was removed from Meridian";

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
    #[error("apply snapshot")]
    Join(#[from] JoinError),
    #[error("apply snapshot")]
    Event(#[from] EventError),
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

/// Finds or claims the snapshot's server and records what it runs, in one
/// write transaction. Says whether pages would now draw anything
/// differently.
pub async fn apply(store: &Store, snapshot: &Snapshot, token_id: i64) -> Result<bool, IngestError> {
    let mut tx = store.write().await?;
    // Taken once the write lock is held, so `last_seen_at` never lags a
    // commit that waited for it.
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
        sqlx::query(
            "UPDATE servers SET collect_health = $1, collect_reported_at = $2 WHERE id = $3",
        )
        .bind(Json(collect))
        .bind(now)
        .bind(server.id)
        .execute(&mut *tx)
        .await?;
    }
    let placements_changed = placements::record(&mut tx, snapshot, server.id).await?;
    tx.commit().await?;
    Ok(placements_changed || server_changed || was_quiet || took_over)
}

/// The server this snapshot speaks for, made if there is none, and whether
/// it took the place of a rebuilt server.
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
    let found = find(db, snapshot, token).await?;
    let server = if let Some(server) = found {
        server
    } else {
        create(db, snapshot, now).await?
    };
    if server.deleted_at.is_some() {
        return Err(IngestError::Rejected(REMOVED.to_owned()));
    }

    // A rebuild joins with a new machine id, so it gets a row and a place on
    // the mesh of its own. Once the old machine has been silent long enough,
    // the old server is replaced by this one: the services pinned to it, and
    // the projects that name it, move here, and it is removed, whether or
    // not anything moved. Only a node on the mesh takes it over: it alone
    // can run them.
    let mut took_over = false;
    if server.machine_id.as_deref() == Some(machine)
        && server.is_live_node()
        && let Some(old) = reclaimable_named(db, snapshot, token, now).await?
    {
        take_over(db, &old, &server, now).await?;
        took_over = true;
    }

    if !speaks_for(db, &server, token, now).await? {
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
    Ok((server, took_over))
}

/// Moves what was `old`'s, a rebuilt server, to `new`, its rebuild: the
/// services pinned to it (`services.server_id`, see `placement`), whose
/// desired state then deploys the ones with a volume there, and the
/// projects that name it among their nodes. Every other service already
/// runs on every node its project may use. Then it removes `old` as the
/// Servers page does, so it leaves the mesh and gives up its indexes, and
/// its agent tokens stop working. Its machine has been silent long enough
/// to reclaim, so it holds no agent line to hang up; one left goes at its
/// next recheck.
async fn take_over(
    db: &mut PgConnection,
    old: &Server,
    new: &Server,
    now: OffsetDateTime,
) -> Result<(), IngestError> {
    sqlx::query("UPDATE services SET server_id = $1, updated_at = $2 WHERE server_id = $3")
        .bind(new.id)
        .bind(now)
        .bind(old.id)
        .execute(&mut *db)
        .await?;
    sqlx::query(
        "INSERT INTO project_nodes (project_id, server_id)
         SELECT project_id, $1 FROM project_nodes WHERE server_id = $2
         ON CONFLICT DO NOTHING",
    )
    .bind(new.id)
    .bind(old.id)
    .execute(&mut *db)
    .await?;
    join::delete(db, old.id, now).await?;
    events::record(
        &mut *db,
        Event {
            action: "server.removed",
            actor: None,
            subject: Some(Subject {
                kind: SubjectType::Server,
                id: old.id,
            }),
            details: events::summary(format!(
                "{} was rebuilt as {}, which took its place",
                old.name, new.name
            )),
            at: now,
        },
    )
    .await?;
    Ok(())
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
) -> Result<Option<Server>, IngestError> {
    if let Some(id) = token.server_id
        && let Some(server) = servers::get(&mut *db, id).await?
    {
        return Ok(Some(server));
    }
    if let Some(server) = by_machine_id(db, &snapshot.machine_id).await? {
        return Ok(Some(server));
    }
    unclaimed(db, snapshot).await
}

/// An unclaimed server (no machine id yet) with exactly this hostname, then
/// this name; then the one unclaimed server whose name shares the host's
/// first DNS label.
async fn unclaimed(
    db: &mut PgConnection,
    snapshot: &Snapshot,
) -> Result<Option<Server>, IngestError> {
    let host = snapshot.hostname.as_str();
    let by_host = sqlx::query_scalar::<_, i64>(
        "SELECT id FROM servers
           WHERE machine_id IS NULL AND deleted_at IS NULL AND hostname = $1
           ORDER BY id LIMIT 1",
    )
    .bind(host)
    .fetch_optional(&mut *db)
    .await?;
    let by_name = match by_host {
        Some(id) => Some(id),
        None => {
            sqlx::query_scalar::<_, i64>(
                "SELECT id FROM servers
                   WHERE machine_id IS NULL AND deleted_at IS NULL AND name = $1
                   ORDER BY id LIMIT 1",
            )
            .bind(host)
            .fetch_optional(&mut *db)
            .await?
        }
    };
    if let Some(id) = by_name {
        return Ok(servers::get(&mut *db, id).await?);
    }
    if is_ip(host) {
        return Ok(None);
    }
    let candidates = sqlx::query_as::<_, (i64, String, String)>(
        "SELECT id, name, hostname FROM servers
           WHERE machine_id IS NULL AND deleted_at IS NULL ORDER BY id",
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

/// A node known by exactly this host (hostname first, then name), on
/// another machine, whose agent has gone silent long enough to reclaim and
/// that this token may speak for: a rebuilt machine takes it over, whether
/// or not services are pinned to it or projects name it. Only a node: a
/// builder or control server that shares a hostname is never taken.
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

/// Whether `token` may report for `server`: the token bound to it may, and
/// any token may while no other live token is the server's. Past that, a
/// server's own token may take a server that has been silent long enough
/// to reclaim, when the token was made since it fell silent: a rebuilt
/// machine's new join. A token older than that silence belongs to another
/// live machine, and a fleet token is one secret on many machines, so
/// neither takes a server that has a token of its own.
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
    Ok(!token.fleet
        && reclaimable(server, now)
        && server
            .last_seen_at
            .is_some_and(|seen| token.created_at > seen))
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
