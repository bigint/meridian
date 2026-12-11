//! Liveness heard from agents and nodes lives here, not in a write per snapshot or poll.
//! Reads take the newer of this and Postgres; [`Presence::write_back`] checkpoints it in one statement per table.

use std::collections::HashMap;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};

use serde_json::Value;
use sqlx::types::Json;
use time::OffsetDateTime;
use uuid::Uuid;

use super::{Store, Tx, WRITE_LOCK};
use crate::ingest::STALE_AFTER;
use crate::servers::Server;

/// What is known of a server's liveness.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Seen {
    /// The snapshot agent's last word.
    pub agent: Option<OffsetDateTime>,
    /// meridian-node's last word.
    pub node: Option<OffsetDateTime>,
}

impl Seen {
    /// The newer of each time here and in Postgres.
    pub fn over(self, agent: Option<OffsetDateTime>, node: Option<OffsetDateTime>) -> Self {
        Self {
            agent: self.agent.max(agent),
            node: self.node.max(node),
        }
    }
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
struct Heard {
    seen: Seen,
    memory_free: Option<i64>,
    /// Moves with every telemetry batch, so it is never a change to write at once.
    collect: Option<Value>,
    connectors: Option<OffsetDateTime>,
}

#[derive(Clone, Debug, Default)]
struct Entry {
    heard: Heard,
    /// What Postgres has, as far as this process knows.
    written: Heard,
    /// As last announced: the agent's and the node's.
    live: (bool, bool),
    /// When the node spoke again after going quiet, as far as this process saw.
    back: Option<OffsetDateTime>,
}

impl Entry {
    fn unwritten(&self) -> bool {
        self.heard != self.written
    }
}

#[derive(Debug, Default)]
struct Inner {
    servers: HashMap<Uuid, Entry>,
}

#[derive(Clone, Debug, Default)]
pub struct Presence {
    inner: Arc<Mutex<Inner>>,
}

impl Presence {
    pub fn heard_agent(
        &self,
        server: Uuid,
        at: OffsetDateTime,
        memory_free: Option<i64>,
        collect: Option<Value>,
    ) {
        self.hear(server, |heard| {
            heard.seen.agent = heard.seen.agent.max(Some(at));
            heard.memory_free = memory_free.or(heard.memory_free);
            heard.collect = collect.or(heard.collect.take());
        });
    }

    pub fn heard_node(&self, server: Uuid, at: OffsetDateTime) {
        let mut inner = self.lock();
        let entry = inner.servers.entry(server).or_default();
        if returned(entry.heard.seen.node, at) {
            entry.back = Some(at);
        }
        entry.heard.seen.node = entry.heard.seen.node.max(Some(at));
    }

    /// When the server's node spoke again after going quiet: it needs a moment to take up its work.
    pub fn back(&self, server: Uuid) -> Option<OffsetDateTime> {
        self.lock()
            .servers
            .get(&server)
            .and_then(|entry| entry.back)
    }

    /// The node reported the connectors it runs, and they are the ones Postgres has.
    pub fn heard_connectors(&self, server: Uuid, at: OffsetDateTime) {
        self.hear(server, |heard| {
            heard.connectors = heard.connectors.max(Some(at));
        });
    }

    pub fn seen(&self, server: Uuid) -> Seen {
        self.lock()
            .servers
            .get(&server)
            .map_or_default(|entry| entry.heard.seen)
    }

    pub fn overlay(&self, server: &mut Server) {
        if let Some(entry) = self.lock().servers.get(&server.id) {
            apply(&entry.heard, server);
        }
    }

    pub fn overlay_all(&self, servers: &mut [Server]) {
        let inner = self.lock();
        for server in servers {
            if let Some(entry) = inner.servers.get(&server.id) {
                apply(&entry.heard, server);
            }
        }
    }

    /// Adds what Postgres knows, so a server that never speaks again still goes quiet.
    pub async fn seed(&self, store: &Store) -> Result<(), sqlx::Error> {
        let rows = sqlx::query_as::<_, (Uuid, Option<OffsetDateTime>, Option<OffsetDateTime>)>(
            "SELECT id, last_seen_at, node_seen_at FROM servers WHERE deleted_at IS NULL",
        )
        .fetch_all(store.read())
        .await?;
        let mut inner = self.lock();
        for (id, agent, node) in rows {
            let entry = inner.servers.entry(id).or_default();
            // Another replica heard it come back.
            if let Some(node) = node
                && returned(entry.heard.seen.node, node)
            {
                entry.back = Some(node);
            }
            entry.heard.seen = entry.heard.seen.over(agent, node);
            entry.written.seen = Seen { agent, node };
        }
        Ok(())
    }

    /// Judges every server again; the ones that went quiet or came back. Drops quiet ones already written.
    pub fn flips(&self, judge: impl Fn(Seen) -> (bool, bool)) -> Vec<Uuid> {
        let mut flipped = Vec::new();
        self.lock().servers.retain(|id, entry| {
            let live = judge(entry.heard.seen);
            if live != entry.live {
                entry.live = live;
                flipped.push(*id);
            }
            live != (false, false) || entry.unwritten()
        });
        flipped
    }

    /// Shares the write lock like a scoped writer: it only raises times and sets what memory has newer,
    /// so it runs beside scoped writers, while a global writer, which may lock servers rows in any order,
    /// never runs beside it. Only what changed since the last one is written; what changes while it runs
    /// waits for the next one.
    pub async fn write_back(&self, store: &Store) -> Result<(), sqlx::Error> {
        let mut servers: Vec<(Uuid, Heard, bool)> = self
            .lock()
            .servers
            .iter()
            .filter(|(_, entry)| entry.unwritten())
            .map(|(id, entry)| {
                let connectors = entry.heard.connectors != entry.written.connectors;
                (*id, entry.heard.clone(), connectors)
            })
            .collect();
        if servers.is_empty() {
            return Ok(());
        }
        // One order for every writer of these rows, so two never wait on each other in a ring.
        servers.sort_unstable_by_key(|(id, _, _)| *id);

        let mut tx = store.write.begin().await?;
        sqlx::query("SELECT pg_advisory_xact_lock_shared($1)")
            .bind(WRITE_LOCK)
            .execute(&mut *tx)
            .await?;
        write_servers(&mut tx, &servers).await?;
        tx.commit().await?;

        let mut inner = self.lock();
        for (id, written, _) in servers {
            if let Some(entry) = inner.servers.get_mut(&id) {
                entry.written = written;
            }
        }
        Ok(())
    }

    fn hear(&self, server: Uuid, change: impl FnOnce(&mut Heard)) {
        let mut inner = self.lock();
        let entry = inner.servers.entry(server).or_default();
        change(&mut entry.heard);
    }

    fn lock(&self) -> MutexGuard<'_, Inner> {
        // Plain maps stay well-formed through a panic; liveness beats taking ingest down.
        self.inner.lock().unwrap_or_else(PoisonError::into_inner)
    }
}

/// Whether a word at `at` ends a silence: none before it, or the last one too long ago to count.
fn returned(last: Option<OffsetDateTime>, at: OffsetDateTime) -> bool {
    last.is_none_or(|last| at - last > STALE_AFTER)
}

async fn write_servers(tx: &mut Tx, servers: &[(Uuid, Heard, bool)]) -> Result<(), sqlx::Error> {
    let ids: Vec<Uuid> = servers.iter().map(|(id, _, _)| *id).collect();
    let agents: Vec<Option<OffsetDateTime>> =
        servers.iter().map(|(_, h, _)| h.seen.agent).collect();
    let nodes: Vec<Option<OffsetDateTime>> = servers.iter().map(|(_, h, _)| h.seen.node).collect();
    let memory: Vec<Option<i64>> = servers.iter().map(|(_, h, _)| h.memory_free).collect();
    let collect: Vec<Option<Json<&Value>>> = servers
        .iter()
        .map(|(_, h, _)| h.collect.as_ref().map(Json))
        .collect();
    sqlx::query(
        "UPDATE servers SET last_seen_at = GREATEST(servers.last_seen_at, h.agent),
           node_seen_at = GREATEST(servers.node_seen_at, h.node),
           memory_free = COALESCE(h.memory_free, servers.memory_free),
           collect_health = COALESCE(h.collect, servers.collect_health)
         FROM UNNEST($1::UUID[], $2::TIMESTAMPTZ[], $3::TIMESTAMPTZ[], $4::BIGINT[], $5::JSONB[])
           AS h (id, agent, node, memory_free, collect)
         WHERE servers.id = h.id",
    )
    .bind(&ids)
    .bind(&agents)
    .bind(&nodes)
    .bind(&memory)
    .bind(&collect)
    .execute(&mut **tx)
    .await?;

    let (ids, ats): (Vec<Uuid>, Vec<OffsetDateTime>) = servers
        .iter()
        .filter(|(_, _, changed)| *changed)
        .filter_map(|(id, h, _)| h.connectors.map(|at| (*id, at)))
        .unzip();
    if ids.is_empty() {
        return Ok(());
    }
    // Only servers still here: a removed one's row went with it.
    sqlx::query(
        "INSERT INTO tunnel_reports (server_id, reported_at)
         SELECT h.id, h.at FROM UNNEST($1::UUID[], $2::TIMESTAMPTZ[]) AS h (id, at)
           JOIN servers ON servers.id = h.id
         ORDER BY h.id
         ON CONFLICT (server_id) DO UPDATE
           SET reported_at = GREATEST(tunnel_reports.reported_at, excluded.reported_at)",
    )
    .bind(&ids)
    .bind(&ats)
    .execute(&mut **tx)
    .await
    .map(drop)
}

fn apply(heard: &Heard, server: &mut Server) {
    server.last_seen_at = server.last_seen_at.max(heard.seen.agent);
    server.node_seen_at = server.node_seen_at.max(heard.seen.node);
    server.memory_free = heard.memory_free.or(server.memory_free);
    if let Some(collect) = &heard.collect {
        server.collect_health = Some(Json(collect.clone()));
    }
}
