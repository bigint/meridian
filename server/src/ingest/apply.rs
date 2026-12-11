//! A token bound to one server can't report for another; a removed server stays removed until it joins again.
//! A snapshot from the token's own server and machine is routine: it reads first, then locks only its server
//! when something changed. Anything else (a first claim, a rebuild, a takeover) takes the global lock.

use serde_json::Value;
use sqlx::PgConnection;
use sqlx::types::Json;
use time::OffsetDateTime;
use uuid::Uuid;

use super::snapshot::Snapshot;
use super::{placements, reclaimable, stale};
use crate::agents::{self, AgentToken, AgentTokenError};
use crate::join::{self, JoinError};
use crate::regions;
use crate::servers::{self, Labels, Server};
use crate::store::{Presence, Scope, Store};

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
    let presence = store.presence();
    let mut db = store.read().acquire().await?;
    let now = crate::store::now();
    // As it stands now: a snapshot applied since may have bound it.
    let token = agents::get(&mut *db, token.id)
        .await?
        .unwrap_or_else(|| token.clone());
    if token.revoked_at.is_some() {
        return Ok(vec![REVOKED.to_owned()]);
    }
    if bound_elsewhere(&mut db, presence, &token, &snapshot.machine_id, now).await? {
        return Ok(vec![BOUND_ELSEWHERE.to_owned()]);
    }
    let Some(server) = by_machine_id(&mut db, presence, &snapshot.machine_id).await? else {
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
) -> Result<Option<Uuid>, IngestError> {
    let presence = store.presence();
    let now = crate::store::now();
    let mut db = store.read().acquire().await?;
    let token = live_token(&mut db, token_id).await?;
    let Some(server) = routine(&mut db, presence, snapshot, &token, now).await? else {
        drop(db);
        return apply_claimed(store, snapshot, token_id).await;
    };
    let was_quiet = server.last_seen_at.is_none() || stale(&server, now);
    let unchanged = server.last_seen_at.is_some()
        && !Noted::new(&server, snapshot).differs(&server)
        && !placements::diff(&mut db, snapshot, server.id).await?;
    drop(db);
    if unchanged {
        hear(presence, &server, snapshot, now);
        return Ok(was_quiet.then_some(server.id));
    }

    let mut tx = store.write_in(Scope::Server(server.id)).await?;
    // Again under the lock: a global writer may have removed, revoked or rebound it since.
    let token = live_token(&mut tx, token_id).await?;
    let Some(server) = routine(&mut tx, presence, snapshot, &token, now).await? else {
        drop(tx);
        return apply_claimed(store, snapshot, token_id).await;
    };
    let server_changed = note(&mut tx, &server, snapshot, now).await?;
    let placements_changed = placements::record(&mut tx, snapshot, server.id).await?;
    tx.commit().await?;
    hear(presence, &server, snapshot, now);
    Ok((server_changed || placements_changed || was_quiet).then_some(server.id))
}

/// A claim may move a machine id, take over a server or delete one, across servers.
async fn apply_claimed(
    store: &Store,
    snapshot: &Snapshot,
    token_id: Uuid,
) -> Result<Option<Uuid>, IngestError> {
    let presence = store.presence();
    let mut tx = store.write().await?;
    // Taken once the write lock is held, so `last_seen_at` never lags a commit that waited for it.
    let now = crate::store::now();
    let token = live_token(&mut tx, token_id).await?;
    let (server, took_over) = claim(&mut tx, presence, snapshot, &token, now).await?;
    let was_quiet = server.last_seen_at.is_none() || stale(&server, now);
    let server_changed = note(&mut tx, &server, snapshot, now).await?;
    let placements_changed = placements::record(&mut tx, snapshot, server.id).await?;
    tx.commit().await?;
    hear(presence, &server, snapshot, now);
    Ok((placements_changed || server_changed || was_quiet || took_over).then_some(server.id))
}

async fn live_token(db: &mut PgConnection, id: Uuid) -> Result<AgentToken, IngestError> {
    let token = agents::get(db, id).await?.ok_or(IngestError::NoToken)?;
    if token.revoked_at.is_some() {
        return Err(IngestError::Rejected(REVOKED.to_owned()));
    }
    Ok(token)
}

/// The token's own server on the machine it already has, with no older server of that name to take over.
async fn routine(
    db: &mut PgConnection,
    presence: &Presence,
    snapshot: &Snapshot,
    token: &AgentToken,
    now: OffsetDateTime,
) -> Result<Option<Server>, IngestError> {
    let machine = snapshot.machine_id.as_str();
    let Some(id) = token.server_id.filter(|_| !machine.is_empty()) else {
        return Ok(None);
    };
    let Some(server) = fresh_server(db, presence, id).await? else {
        return Ok(None);
    };
    if server.deleted_at.is_some() || server.machine_id.as_deref() != Some(machine) {
        return Ok(None);
    }
    if server.is_live_node()
        && reclaimable_named(db, presence, snapshot, token, now)
            .await?
            .is_some()
    {
        return Ok(None);
    }
    Ok(Some(server))
}

/// Liveness, free memory and collection health live in memory until the next checkpoint.
fn hear(presence: &Presence, server: &Server, snapshot: &Snapshot, now: OffsetDateTime) {
    let collect = snapshot.collect.clone().map(Value::Object);
    presence.heard_agent(
        server.id,
        now,
        snapshot.interval,
        snapshot.memory_free,
        collect,
    );
}

/// What the agent says of its server, as the servers row keeps it.
struct Noted<'a> {
    machine_id: Option<&'a str>,
    labels: Labels,
    agent_version: &'a str,
    interval: Option<i64>,
    latitude: Option<f64>,
    longitude: Option<f64>,
}

impl<'a> Noted<'a> {
    fn new(server: &Server, snapshot: &'a Snapshot) -> Self {
        let (latitude, longitude) = snapshot
            .location()
            .map_or((server.latitude, server.longitude), |(lat, lng)| {
                (Some(lat), Some(lng))
            });
        Self {
            machine_id: Some(snapshot.machine_id.as_str()).filter(|m| !m.is_empty()),
            labels: snapshot.label_map(),
            agent_version: snapshot.agent_version.as_str(),
            interval: snapshot.interval,
            latitude,
            longitude,
        }
    }

    fn differs(&self, server: &Server) -> bool {
        server.machine_id.as_deref() != self.machine_id
            || server.labels.0 != self.labels
            || server.agent_version.as_deref() != Some(self.agent_version)
            || server.interval_seconds != self.interval
            || server.latitude != self.latitude
            || server.longitude != self.longitude
    }
}

/// True if a page now shows the server differently. Raises `last_seen_at` too, as the row is written anyway.
async fn note(
    db: &mut PgConnection,
    server: &Server,
    snapshot: &Snapshot,
    now: OffsetDateTime,
) -> Result<bool, sqlx::Error> {
    let noted = Noted::new(server, snapshot);
    let changed = noted.differs(server);
    // A server with no region yet starts in the nearest one to its place.
    let nearest = noted
        .latitude
        .zip(noted.longitude)
        .map(|(latitude, longitude)| regions::nearest(latitude, longitude).code);
    sqlx::query(
        "UPDATE servers SET machine_id = $1, labels = $2, agent_version = $3, interval_seconds = $4,
           latitude = $5, longitude = $6, region = COALESCE(region, $9),
           last_seen_at = GREATEST(last_seen_at, $7), updated_at = $7
         WHERE id = $8",
    )
    .bind(noted.machine_id)
    .bind(Json(&noted.labels))
    .bind(noted.agent_version)
    .bind(noted.interval)
    .bind(noted.latitude)
    .bind(noted.longitude)
    .bind(now)
    .bind(server.id)
    .bind(nearest)
    .execute(db)
    .await?;
    Ok(changed || (server.region.is_none() && nearest.is_some()))
}

async fn claim(
    db: &mut PgConnection,
    presence: &Presence,
    snapshot: &Snapshot,
    token: &AgentToken,
    now: OffsetDateTime,
) -> Result<(Server, bool), IngestError> {
    let machine = snapshot.machine_id.as_str();
    if bound_elsewhere(db, presence, token, machine, now).await? {
        return Err(IngestError::Rejected(
            "This token belongs to another server".to_owned(),
        ));
    }
    let server = match token.server_id {
        Some(id) => fresh_server(db, presence, id).await?,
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
        && let Some(old) = reclaimable_named(db, presence, snapshot, token, now).await?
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
    presence: &Presence,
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
        let Some(server) = fresh_server(db, presence, id).await? else {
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
    presence: &Presence,
    token: &AgentToken,
    machine: &str,
    now: OffsetDateTime,
) -> Result<bool, IngestError> {
    let Some(id) = token.server_id else {
        return Ok(false);
    };
    let Some(bound) = fresh_server(db, presence, id).await? else {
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
    presence: &Presence,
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
        Some(id) => fresh_server(db, presence, id).await,
        None => Ok(None),
    }
}

/// With liveness heard since the last checkpoint, so a live server never looks reclaimable.
async fn fresh_server(
    db: &mut PgConnection,
    presence: &Presence,
    id: Uuid,
) -> Result<Option<Server>, sqlx::Error> {
    let mut server = servers::get(db, id).await?;
    if let Some(server) = server.as_mut() {
        presence.overlay(server);
    }
    Ok(server)
}
