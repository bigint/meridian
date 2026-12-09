//! Live data across replicas. An agent's line reaches one replica; a browser that wants its stats,
//! logs or traffic may be on another. Each replica notes in Postgres where peers reach it and which
//! agents' lines it holds. A replica asks the one holding a line, over a peer link, to lease what
//! its browsers want, and that one sends the frames back on the link, each after a line naming
//! what it is for.

use std::collections::HashMap;
use std::time::Duration;

use axum::extract::State;
use axum::extract::ws::{
    Message, Utf8Bytes, WebSocket, WebSocketUpgrade, rejection::WebSocketUpgradeRejection,
};
use axum::http::{HeaderMap, StatusCode, header};
use axum::response::{IntoResponse, Response};
use futures_util::{SinkExt as _, StreamExt as _};
use hmac::{Hmac, KeyInit as _, Mac as _};
use meridian_proto::runtime::report;
use serde::{Deserialize, Serialize};
use sha2::Sha256;
use subtle::ConstantTimeEq as _;
use tokio::sync::mpsc;
use tokio::time::Instant;
use tokio_tungstenite::tungstenite::client::IntoClientRequest as _;
use tokio_tungstenite::tungstenite::http::HeaderValue;
use tokio_util::sync::CancellationToken;
use uuid::Uuid;

use super::registry::{ConnId, LEASE, Outbox};
use super::traffic::FLEET;
use super::{Hub, Placement, socket};
use crate::api::AppState;
use crate::config::Config;

pub const PEER_PATH: &str = "/agent/peer";
/// How often a replica says it is here, and forgets replicas long gone.
const HEARTBEAT: Duration = Duration::from_secs(10);
/// A replica not heard from for this long holds no line.
const GONE_AFTER: &str = "1 minute";
const FORGET_AFTER: &str = "1 hour";
/// Lines move rarely: who holds one is looked up again this often.
const OWNER_FOR: Duration = Duration::from_secs(10);
const MAX_OWNERS: usize = 10_000;
const LINK_IDLE: Duration = Duration::from_mins(1);
const DIAL_TIMEOUT: Duration = Duration::from_secs(10);
const SWEEP_EVERY: Duration = Duration::from_secs(5);
const ASKS_BUFFER: usize = 256;
const MAX_ASK: usize = 4096;

/// This replica, as its peers know it.
#[derive(Clone, Debug)]
pub struct Replica {
    pub id: Uuid,
    url: String,
    /// What a peer shows to be one: every replica derives it from the same secret key.
    pub(super) key: String,
}

impl Replica {
    pub fn new(config: &Config) -> Self {
        // Any key length is a valid HMAC key.
        let mut mac = Hmac::<Sha256>::new_from_slice(config.secret_key.as_bytes())
            .unwrap_or_else(|_| unreachable!());
        mac.update(b"meridian peer");
        Self {
            id: Uuid::from_u128(rand::random()),
            url: config.peer_url.as_str().trim_end_matches('/').to_owned(),
            key: hex::encode(mac.finalize().into_bytes()),
        }
    }
}

/// What a replica asks of the one holding a line: what its browsers want, renewed as they do.
#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub(super) enum Ask {
    Watch {
        server: Uuid,
    },
    Tail {
        placement: Uuid,
        server: Uuid,
        container: String,
        backlog: u32,
        /// For traffic, which takes the proxy's requests, not its logs.
        traffic: bool,
    },
}

impl Ask {
    fn server(&self) -> Uuid {
        match self {
            Self::Watch { server } | Self::Tail { server, .. } => *server,
        }
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
struct Peer {
    id: Uuid,
    url: String,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
enum Kind {
    Stats,
    Logs,
    Traffic,
}

impl Hub {
    pub(super) fn ask(&self, ask: Ask) {
        let _ = self.inner.asks.send(ask);
    }

    /// The line of the server is this replica's now.
    pub(super) async fn line_here(&self, server: Uuid) {
        let noted = sqlx::query(
            "INSERT INTO agent_lines (server_id, replica_id, at) VALUES ($1, $2, now())
             ON CONFLICT (server_id) DO UPDATE SET replica_id = excluded.replica_id, at = excluded.at",
        )
        .bind(server)
        .bind(self.replica())
        .execute(self.store().notes())
        .await;
        if let Err(err) = noted {
            tracing::warn!(error = report(&err), "live: couldn't note an agent's line");
        }
    }

    /// Unless another replica took it since.
    pub(super) fn line_gone(&self, server: Uuid) {
        let hub = self.clone();
        tokio::spawn(async move {
            let _ = sqlx::query("DELETE FROM agent_lines WHERE server_id = $1 AND replica_id = $2")
                .bind(server)
                .bind(hub.replica())
                .execute(hub.store().notes())
                .await;
        });
    }

    pub(super) async fn ask_peers(
        &self,
        mut asks: mpsc::UnboundedReceiver<Ask>,
        cancel: CancellationToken,
    ) {
        let mut owners: HashMap<Uuid, (Option<Peer>, Instant)> = HashMap::new();
        let mut links: HashMap<Uuid, mpsc::Sender<String>> = HashMap::new();
        let mut beat = tokio::time::interval(HEARTBEAT);
        loop {
            let ask = tokio::select! {
                () = cancel.cancelled() => return,
                _ = beat.tick() => {
                    self.heartbeat().await;
                    links.retain(|_, link| !link.is_closed());
                    continue;
                }
                ask = asks.recv() => match ask {
                    Some(ask) => ask,
                    None => return,
                },
            };
            let server = ask.server();
            let owner = match owners.get(&server) {
                Some((owner, at)) if at.elapsed() < OWNER_FOR => owner.clone(),
                _ => {
                    let owner = self.owner(server).await;
                    if owners.len() >= MAX_OWNERS {
                        owners.clear();
                    }
                    owners.insert(server, (owner.clone(), Instant::now()));
                    owner
                }
            };
            let Some(peer) = owner.filter(|peer| peer.id != self.replica()) else {
                continue;
            };
            let link = if let Some(link) = links.get(&peer.id).filter(|link| !link.is_closed()) {
                link.clone()
            } else {
                let (link, asked) = mpsc::channel(ASKS_BUFFER);
                tokio::spawn(self.clone().link(peer.clone(), asked, cancel.clone()));
                links.insert(peer.id, link.clone());
                link
            };
            // Strings and ids only: it always serializes.
            let _ = link.try_send(serde_json::to_string(&ask).unwrap_or_default());
        }
    }

    async fn heartbeat(&self) {
        let replica = &self.inner.replica;
        let said = async {
            let db = self.store().notes();
            sqlx::query(
                "INSERT INTO replicas (id, url, seen_at) VALUES ($1, $2, now())
                 ON CONFLICT (id) DO UPDATE SET url = excluded.url, seen_at = excluded.seen_at",
            )
            .bind(replica.id)
            .bind(&replica.url)
            .execute(db)
            .await?;
            sqlx::query("DELETE FROM replicas WHERE seen_at < now() - $1::interval")
                .bind(FORGET_AFTER)
                .execute(db)
                .await?;
            sqlx::query("DELETE FROM agent_lines WHERE replica_id NOT IN (SELECT id FROM replicas)")
                .execute(db)
                .await
                .map(drop)
        };
        if let Err(err) = said.await {
            tracing::warn!(
                error = report(&err),
                "live: couldn't tell the other replicas it is here"
            );
        }
    }

    async fn owner(&self, server: Uuid) -> Option<Peer> {
        let found = sqlx::query_as::<_, (Uuid, String)>(
            "SELECT replicas.id, replicas.url FROM agent_lines
               JOIN replicas ON replicas.id = agent_lines.replica_id
             WHERE agent_lines.server_id = $1
               AND replicas.seen_at > now() - $2::interval",
        )
        .bind(server)
        .bind(GONE_AFTER)
        .fetch_optional(self.store().read())
        .await;
        match found {
            Ok(found) => found.map(|(id, url)| Peer { id, url }),
            Err(err) => {
                tracing::warn!(error = report(&err), "live: couldn't find whose line it is");
                None
            }
        }
    }

    /// Ends once idle, closed or failed; the next ask makes it again.
    async fn link(self, peer: Peer, mut asked: mpsc::Receiver<String>, cancel: CancellationToken) {
        let url = format!("ws{}{PEER_PATH}", peer.url.trim_start_matches("http"));
        let Ok(mut request) = url.as_str().into_client_request() else {
            return;
        };
        let Ok(bearer) = HeaderValue::from_str(&format!("Bearer {}", self.inner.replica.key))
        else {
            return;
        };
        request.headers_mut().insert(header::AUTHORIZATION, bearer);
        let mut ws = match tokio::time::timeout(
            DIAL_TIMEOUT,
            tokio_tungstenite::connect_async(request),
        )
        .await
        {
            Ok(Ok((ws, _))) => ws,
            Ok(Err(err)) => {
                tracing::warn!(peer = %peer.url, error = report(&err), "live: couldn't reach a peer");
                return;
            }
            Err(_) => {
                tracing::warn!(peer = %peer.url, "live: a peer didn't answer");
                return;
            }
        };
        let mut idle_at = Instant::now() + LINK_IDLE;
        loop {
            use tokio_tungstenite::tungstenite::Message as Wire;
            tokio::select! {
                () = cancel.cancelled() => break,
                () = tokio::time::sleep_until(idle_at) => break,
                ask = asked.recv() => {
                    let Some(ask) = ask else { break };
                    idle_at = Instant::now() + LINK_IDLE;
                    if ws.send(Wire::text(ask)).await.is_err() {
                        break;
                    }
                }
                received = ws.next() => match received {
                    Some(Ok(Wire::Text(text))) => self.delivered(text.as_str()),
                    Some(Ok(Wire::Close(_)) | Err(_)) | None => break,
                    Some(Ok(_)) => {}
                },
            }
        }
        let _ = ws.close(None).await;
    }

    /// A frame from a peer, after its first line, goes to this replica's browsers as if its own.
    fn delivered(&self, text: &str) {
        let Some((head, frame)) = text.split_once('\n') else {
            return;
        };
        let frame = Utf8Bytes::from(frame);
        let registry = self.registry();
        match head.split_once(' ') {
            Some(("stats", key)) => {
                if let Ok(server) = key.parse::<Uuid>() {
                    registry.stats.send_relayed(&server, &frame);
                }
            }
            Some(("logs", key)) => {
                if let Ok(placement) = key.parse::<Uuid>() {
                    registry.logs.send_relayed(&placement, &frame);
                }
            }
            Some(("traffic", _)) => registry.traffic.send_relayed(FLEET, &frame),
            _ => {}
        }
    }

    /// A peer's link: what it asks is leased here, and the frames go back to it.
    async fn peer(self, mut ws: WebSocket) {
        let id = self.next_id();
        let (outbox, mut outgoing) = Outbox::new(self.shutdown());
        let mut held: HashMap<(Kind, Uuid), Instant> = HashMap::new();
        let mut sweep = tokio::time::interval(SWEEP_EVERY);
        let closed = outbox.closed().clone();
        loop {
            tokio::select! {
                () = closed.cancelled() => {
                    socket::flush(&mut ws, &mut outgoing).await;
                    break;
                }
                Some(message) = outgoing.recv() => {
                    if !socket::write(&mut ws, Message::Text(message)).await {
                        break;
                    }
                }
                _ = sweep.tick() => {
                    let now = Instant::now();
                    let mut registry = self.registry();
                    held.retain(|(kind, key), until| {
                        let keep = *until > now;
                        if !keep {
                            forget(&mut registry, *kind, *key, id);
                        }
                        keep
                    });
                }
                received = ws.recv() => match received {
                    Some(Ok(Message::Text(text))) => {
                        if let Ok(ask) = serde_json::from_str::<Ask>(text.as_str()) {
                            self.asked(ask, id, &outbox, &mut held);
                        }
                    }
                    Some(Ok(_)) => {}
                    Some(Err(_)) | None => break,
                },
            }
        }
        {
            let mut registry = self.registry();
            for (kind, key) in held.keys() {
                forget(&mut registry, *kind, *key, id);
            }
        }
        outbox.close();
    }

    fn asked(
        &self,
        ask: Ask,
        id: ConnId,
        outbox: &Outbox,
        held: &mut HashMap<(Kind, Uuid), Instant>,
    ) {
        let now = Instant::now();
        match ask {
            Ask::Watch { server } => {
                self.registry()
                    .stats
                    .add(server, id, &outbox.tagged(&format!("stats {server}")));
                held.insert((Kind::Stats, server), now + LEASE);
                self.watch_here(server);
            }
            Ask::Tail {
                placement,
                server,
                container,
                backlog,
                traffic,
            } => {
                {
                    let mut registry = self.registry();
                    if traffic {
                        registry
                            .leases
                            .watch_traffic(FLEET, std::iter::once(server), now);
                        registry
                            .traffic
                            .add(FLEET.to_owned(), id, &outbox.tagged("traffic fleet"));
                        held.insert((Kind::Traffic, Uuid::nil()), now + LEASE);
                    } else {
                        registry.logs.add(
                            placement,
                            id,
                            &outbox.tagged(&format!("logs {placement}")),
                        );
                        held.insert((Kind::Logs, placement), now + LEASE);
                    }
                }
                let placement = Placement {
                    id: placement,
                    server_id: server,
                    container_id: container,
                };
                self.tail_here(&placement, backlog);
            }
        }
    }
}

fn forget(registry: &mut super::registry::Registry, kind: Kind, key: Uuid, id: ConnId) {
    match kind {
        Kind::Stats => registry.stats.remove(&key, id),
        Kind::Logs => registry.logs.remove(&key, id),
        Kind::Traffic => registry.traffic.remove(FLEET, id),
    }
}

pub(super) fn is_peer(replica: &Replica, headers: &HeaderMap) -> bool {
    let given = headers
        .get(header::AUTHORIZATION)
        .and_then(|value| value.to_str().ok())
        .and_then(|value| value.strip_prefix("Bearer "))
        .unwrap_or_default();
    bool::from(given.as_bytes().ct_eq(replica.key.as_bytes()))
}

pub async fn serve(
    State(state): State<AppState>,
    headers: HeaderMap,
    upgrade: Result<WebSocketUpgrade, WebSocketUpgradeRejection>,
) -> Response {
    let hub = state.live;
    if !is_peer(&hub.inner.replica, &headers) {
        return StatusCode::UNAUTHORIZED.into_response();
    }
    let upgrade = match upgrade {
        Ok(upgrade) => upgrade,
        Err(rejection) => return rejection.into_response(),
    };
    upgrade
        .max_message_size(MAX_ASK)
        .max_frame_size(MAX_ASK)
        .on_upgrade(move |ws| hub.peer(ws))
}
