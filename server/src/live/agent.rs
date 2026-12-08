//! An `Authorization` header means an agent, with no cookie fallback, so no Origin check: a site can't make a browser send the token.

use std::collections::HashMap;
use std::time::Duration;
use uuid::Uuid;

use axum::extract::State;
use axum::extract::ws::{
    Message, WebSocket, WebSocketUpgrade, rejection::WebSocketUpgradeRejection,
};
use axum::http::{HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use bytes::Bytes;
use meridian_proto::agent::line::{
    AgentFrame, BACKLOG, Hello, LINE_PROTOCOL, MAX_FRAME_BYTES, PING_INTERVAL, ServerMessage,
};
use meridian_proto::agent::snapshot::ContainerKind;
use meridian_proto::runtime::report;
use sqlx::PgPool;
use tokio::sync::mpsc;
use tokio::time::Instant;

use super::frames::{Sourced, parse_logs, parse_stats, to_agent, to_page};
use super::registry::{ConnId, Outbox};
use super::traffic::FLEET;
use super::{Hub, refuse, socket, tail_message, watch_message};
use crate::agents::{self, AgentToken};
use crate::api::AppState;

const MIN_FRAME_GAP: Duration = Duration::from_millis(500);
const RECHECK_TOKEN: Duration = Duration::from_mins(1);
const MAX_MACHINE_ID: usize = 128;
const SILENT_FOR: Duration = PING_INTERVAL.saturating_mul(10);
const KNOWN_FOR: Duration = Duration::from_secs(10);
const MAX_KNOWN: usize = 64;

pub async fn serve(
    State(state): State<AppState>,
    headers: HeaderMap,
    upgrade: Result<WebSocketUpgrade, WebSocketUpgradeRejection>,
) -> Response {
    let hub = state.live;
    let Some(bearer) = crate::join::bearer(&headers) else {
        return StatusCode::UNAUTHORIZED.into_response();
    };
    let token = match agents::find(hub.store().read(), bearer).await {
        Ok(Some(token)) => token,
        Ok(None) => return StatusCode::UNAUTHORIZED.into_response(),
        Err(err) => {
            tracing::error!(error = report(&err), "agent line token check failed");
            return StatusCode::INTERNAL_SERVER_ERROR.into_response();
        }
    };
    let upgrade = match upgrade {
        Ok(upgrade) => upgrade,
        Err(rejection) => return rejection.into_response(),
    };
    upgrade
        .protocols([LINE_PROTOCOL])
        .max_message_size(MAX_FRAME_BYTES)
        .max_frame_size(MAX_FRAME_BYTES)
        .on_upgrade(move |ws| AgentLine::open(hub, token).run(ws))
}

struct AgentLine {
    hub: Hub,
    id: ConnId,
    token: AgentToken,
    outbox: Outbox,
    outgoing: mpsc::Receiver<axum::extract::ws::Utf8Bytes>,
    server: Option<Uuid>,
    last_stats: Option<Instant>,
    /// Cached so log frames don't each ask Postgres.
    known: HashMap<String, (Instant, Option<(Uuid, ContainerKind)>)>,
}

impl AgentLine {
    fn open(hub: Hub, token: AgentToken) -> Self {
        let (outbox, outgoing) = Outbox::new(hub.shutdown());
        let id = hub.next_id();
        hub.registry().tokens.add(token.id, id, &outbox);
        Self {
            hub,
            id,
            token,
            outbox,
            outgoing,
            server: None,
            last_stats: None,
            known: HashMap::new(),
        }
    }

    async fn run(mut self, mut ws: WebSocket) {
        let start = Instant::now();
        let mut ping = tokio::time::interval_at(start + PING_INTERVAL, PING_INTERVAL);
        let mut recheck = tokio::time::interval_at(start + RECHECK_TOKEN, RECHECK_TOKEN);
        let mut rechecking = true;
        let mut heard = start;
        let closed = self.outbox.closed().clone();
        loop {
            tokio::select! {
                () = closed.cancelled() => {
                    socket::flush(&mut ws, &mut self.outgoing).await;
                    break;
                }
                Some(message) = self.outgoing.recv() => {
                    if !socket::write(&mut ws, Message::Text(message)).await {
                        break;
                    }
                }
                _ = ping.tick() => {
                    if heard.elapsed() >= SILENT_FOR {
                        break;
                    }
                    let message = to_agent(&ServerMessage::Ping);
                    if !socket::write(&mut ws, Message::Text(message)).await
                        || !socket::write(&mut ws, Message::Ping(Bytes::new())).await
                    {
                        break;
                    }
                }
                _ = recheck.tick(), if rechecking => {
                    if !self.token_stands().await {
                        rechecking = false;
                        refuse(self.outbox.clone());
                    }
                }
                received = ws.recv() => {
                    heard = Instant::now();
                    match received {
                        Some(Ok(Message::Text(text))) => self.receive(text.as_bytes()).await,
                        Some(Ok(Message::Binary(bytes))) => self.receive(&bytes).await,
                        Some(Ok(_)) => {}
                        Some(Err(_)) | None => break,
                    }
                },
            }
        }
        self.close();
    }

    /// A failed check is no reason to hang up.
    async fn token_stands(&self) -> bool {
        match agents::get(self.db(), self.token.id).await {
            Ok(token) => token.is_some_and(|t| t.revoked_at.is_none()),
            Err(_) => true,
        }
    }

    async fn receive(&mut self, raw: &[u8]) {
        match self.server {
            Some(server) => self.frame(server, raw).await,
            None => {
                if let Ok(Hello { machine_id }) = serde_json::from_slice(raw) {
                    self.hello(&machine_id).await;
                }
            }
        }
    }

    /// Leases sent while the agent was away were lost, so the running ones go out again.
    async fn hello(&mut self, machine_id: &str) {
        let machine: String = machine_id.trim().chars().take(MAX_MACHINE_ID).collect();
        let Ok(Some(server)) = self.find_server(&machine).await else {
            self.outbox.send(to_agent(&ServerMessage::Rejected));
            return;
        };
        self.outbox.send(to_agent(&ServerMessage::Ready));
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

    async fn frame(&mut self, server: Uuid, raw: &[u8]) {
        let Ok(frame) = serde_json::from_slice::<AgentFrame>(raw) else {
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

    fn close(self) {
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
