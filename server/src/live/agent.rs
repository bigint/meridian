//! An agent's live line. It rides the node's control socket, which drives an [`AgentLine`].

use std::collections::HashMap;
use std::time::Duration;
use uuid::Uuid;

use axum::extract::ws::Utf8Bytes;
use meridian_proto::agent::line::{AgentFrame, BACKLOG};
use meridian_proto::agent::snapshot::ContainerKind;
use meridian_proto::node::control::ToNode;
use sqlx::PgPool;
use tokio::sync::mpsc;
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;

use super::frames::{Sourced, parse_logs, parse_stats, to_agent, to_page};
use super::registry::{ConnId, Outbox};
use super::traffic::FLEET;
use super::{Hub, refuse, tail_message, watch_message};
use crate::agents::{self, AgentToken};

const MIN_FRAME_GAP: Duration = Duration::from_millis(500);
const MAX_MACHINE_ID: usize = 128;
const KNOWN_FOR: Duration = Duration::from_secs(10);
const MAX_KNOWN: usize = 64;

/// Tells the agent its token was revoked, then closes its line; kept by whoever handed the line on.
pub(crate) struct Refuser(Outbox);

impl Refuser {
    pub(crate) fn refuse(&self) {
        refuse(self.0.clone());
    }
}

/// One agent's live line, whichever socket carries it. What it sends the agent goes through its
/// outbox, so the hub can reach it too; [`AgentLine::open`] hands back the other end.
pub(crate) struct AgentLine {
    hub: Hub,
    id: ConnId,
    token: AgentToken,
    outbox: Outbox,
    server: Option<Uuid>,
    last_stats: Option<Instant>,
    /// Cached so log frames don't each ask Postgres.
    known: HashMap<String, (Instant, Option<(Uuid, ContainerKind)>)>,
}

impl AgentLine {
    pub(crate) fn open(hub: Hub, token: AgentToken) -> (Self, mpsc::Receiver<Utf8Bytes>) {
        let (outbox, outgoing) = Outbox::new(hub.shutdown());
        let id = hub.next_id();
        hub.registry().tokens.add(token.id, id, &outbox);
        let line = Self {
            hub,
            id,
            token,
            outbox,
            server: None,
            last_stats: None,
            known: HashMap::new(),
        };
        (line, outgoing)
    }

    /// Cancelled once the line is done: refused, or Meridian shutting down.
    pub(crate) fn closed(&self) -> &CancellationToken {
        self.outbox.closed()
    }

    pub(crate) fn refuser(&self) -> Refuser {
        Refuser(self.outbox.clone())
    }

    /// Leases sent while the agent was away were lost, so the running ones go out again. Once
    /// taken, a hello again changes nothing.
    pub(crate) async fn hello(&mut self, machine_id: &str) {
        if self.server.is_some() {
            return;
        }
        let machine: String = machine_id.trim().chars().take(MAX_MACHINE_ID).collect();
        let Ok(Some(server)) = self.find_server(&machine).await else {
            self.outbox.send(to_agent(&ToNode::Rejected));
            return;
        };
        self.outbox.send(to_agent(&ToNode::Ready));
        self.server = Some(server);
        self.hub.line_here(server).await;
        {
            let mut registry = self.hub.registry();
            registry.agents.add(server, self.id, &self.outbox);
            if let Some(left) = registry.leases.stats_left(server, Instant::now()) {
                self.outbox.send(to_agent(&watch_message(left)));
            }
        }
        let Ok(containers) = sqlx::query_as::<_, (Uuid, String)>(
            "SELECT id, container_id FROM placements WHERE server_id = $1",
        )
        .bind(server)
        .fetch_all(self.db())
        .await
        else {
            return;
        };
        let registry = self.hub.registry();
        let now = Instant::now();
        for (id, container_id) in containers {
            if let Some(left) = registry.leases.tail_left(id, now) {
                let message = tail_message(&container_id, left, BACKLOG);
                self.outbox.send(to_agent(&message));
            }
        }
    }

    async fn find_server(&self, machine: &str) -> Result<Option<Uuid>, sqlx::Error> {
        if machine.is_empty() {
            return Ok(None);
        }
        let Some(token) = agents::get(self.db(), self.token.id).await.ok().flatten() else {
            return Ok(None);
        };
        if token.revoked_at.is_some() {
            return Ok(None);
        }
        let server = match token.server_id {
            Some(id) => {
                sqlx::query_as::<_, (Uuid, Option<String>)>(
                    "SELECT id, machine_id FROM servers WHERE id = $1 AND deleted_at IS NULL",
                )
                .bind(id)
                .fetch_optional(self.db())
                .await?
            }
            None => {
                sqlx::query_as::<_, (Uuid, Option<String>)>(
                    "SELECT id, machine_id FROM servers
                     WHERE machine_id = $1 AND deleted_at IS NULL",
                )
                .bind(machine)
                .fetch_optional(self.db())
                .await?
            }
        };
        let Some((id, Some(found))) = server else {
            return Ok(None);
        };
        if found != machine {
            return Ok(None);
        }
        if token.server_id.is_none() {
            let own = sqlx::query_scalar::<_, i64>(
                "SELECT COUNT(*) FROM agent_tokens
                 WHERE server_id = $1 AND revoked_at IS NULL AND id <> $2",
            )
            .bind(id)
            .bind(token.id)
            .fetch_one(self.db())
            .await?;
            if own > 0 {
                return Ok(None);
            }
        }
        Ok(Some(id))
    }

    /// Dropped until the hello is taken.
    pub(crate) async fn frame(&mut self, frame: AgentFrame) {
        let Some(server) = self.server else {
            return;
        };
        let now = Instant::now();
        match frame {
            AgentFrame::Stats(stats) => {
                if self
                    .last_stats
                    .is_some_and(|last| now - last < MIN_FRAME_GAP)
                {
                    return;
                }
                self.last_stats = Some(now);
                let registry = self.hub.registry();
                if registry.stats.any(&server) {
                    registry
                        .stats
                        .send(&server, &to_page("stats", parse_stats(stats)));
                }
            }
            AgentFrame::Logs(logs) => {
                let Some(batch) = parse_logs(logs) else {
                    return;
                };
                {
                    // Nobody reads it: no need to know whose it is.
                    let registry = self.hub.registry();
                    if registry.logs.is_empty() && !registry.leases.traffic_read(FLEET, server, now)
                    {
                        return;
                    }
                }
                let Some((placement, kind)) = self.placement(server, &batch.container, now).await
                else {
                    return;
                };
                {
                    let registry = self.hub.registry();
                    if registry.logs.any(&placement) {
                        let message = to_page(
                            "logs",
                            Sourced {
                                batch: &batch,
                                source: placement,
                            },
                        );
                        registry.logs.send(&placement, &message);
                    }
                }
                if kind == ContainerKind::Proxy {
                    self.hub.relay_traffic(server, placement, batch);
                }
            }
        }
    }

    async fn placement(
        &mut self,
        server: Uuid,
        container: &str,
        now: Instant,
    ) -> Option<(Uuid, ContainerKind)> {
        if let Some((at, known)) = self.known.get(container)
            && now - *at < KNOWN_FOR
        {
            return *known;
        }
        let found = sqlx::query_as::<_, (Uuid, String)>(
            "SELECT id, kind FROM placements WHERE server_id = $1 AND container_id = $2",
        )
        .bind(server)
        .bind(container)
        .fetch_optional(self.db())
        .await
        .ok()?
        .and_then(|(id, kind)| Some((id, ContainerKind::try_from(kind).ok()?)));
        if self.known.len() >= MAX_KNOWN {
            self.known.retain(|_, (at, _)| now - *at < KNOWN_FOR);
            if self.known.len() >= MAX_KNOWN {
                self.known.clear();
            }
        }
        self.known.insert(container.to_owned(), (now, found));
        found
    }

    fn db(&self) -> &PgPool {
        self.hub.store().read()
    }

    pub(crate) fn close(self) {
        let gone = {
            let mut registry = self.hub.registry();
            registry.tokens.remove(&self.token.id, self.id);
            self.server.filter(|server| {
                registry.agents.remove(server, self.id);
                // A line made again before this one closed keeps the row.
                !registry.agents.any(server)
            })
        };
        if let Some(server) = gone {
            self.hub.line_gone(server);
        }
        self.outbox.close();
    }
}
