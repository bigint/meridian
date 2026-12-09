//! A node's one socket. The node says which desired state it holds; it gets the whole state when
//! that isn't the current one, then a [`Change`] whenever its state moves. Every message or pong
//! from it marks it heard.
//!
//! [`Change`]: meridian_proto::node::control::Change

use std::time::Duration;
use uuid::Uuid;

use axum::extract::State;
use axum::extract::ws::{
    Message, WebSocket, WebSocketUpgrade, rejection::WebSocketUpgradeRejection,
};
use axum::http::{HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use bytes::Bytes;
use meridian_proto::node::Desired;
use meridian_proto::node::control::{
    CONTROL_PROTOCOL, ControlMessage, MAX_CONTROL_BYTES, NodeMessage, PING_EVERY, SILENT_FOR,
};
use meridian_proto::runtime::report;
use tokio::time::{Instant, MissedTickBehavior};

use super::{DesiredError, desired_for};
use crate::agents::{self, AgentToken};
use crate::api::AppState;
use crate::join;
use crate::live::socket;
use crate::servers;
use crate::store;

const RECHECK_TOKEN: Duration = Duration::from_mins(1);
/// Desired state also moves with time: drops expire and a quiet node's units leave the routes.
const LOOK_AGAIN: Duration = Duration::from_secs(30);

pub async fn serve(
    State(state): State<AppState>,
    headers: HeaderMap,
    upgrade: Result<WebSocketUpgrade, WebSocketUpgradeRejection>,
) -> Response {
    let Some(bearer) = join::bearer(&headers) else {
        return StatusCode::UNAUTHORIZED.into_response();
    };
    let token = match agents::find(state.store.read(), bearer).await {
        Ok(Some(token)) => token,
        Ok(None) => return StatusCode::UNAUTHORIZED.into_response(),
        Err(err) => {
            tracing::error!(error = report(&err), "control: token check failed");
            return StatusCode::INTERNAL_SERVER_ERROR.into_response();
        }
    };
    let Some(server) = token.server_id else {
        return StatusCode::UNAUTHORIZED.into_response();
    };
    match servers::get(state.store.read(), server).await {
        Ok(Some(s)) if s.deleted_at.is_none() => {}
        Ok(_) => return StatusCode::UNAUTHORIZED.into_response(),
        Err(err) => {
            tracing::error!(error = report(&err), "control: server check failed");
            return StatusCode::INTERNAL_SERVER_ERROR.into_response();
        }
    }
    let upgrade = match upgrade {
        Ok(upgrade) => upgrade,
        Err(rejection) => return rejection.into_response(),
    };
    upgrade
        .protocols([CONTROL_PROTOCOL])
        .max_message_size(MAX_CONTROL_BYTES)
        .max_frame_size(MAX_CONTROL_BYTES)
        .on_upgrade(move |ws| {
            Control {
                state,
                token,
                server,
                sent: None,
                asked: false,
            }
            .run(ws)
        })
}

struct Control {
    state: AppState,
    token: AgentToken,
    server: Uuid,
    /// What the node holds, as far as this socket knows.
    sent: Option<Desired>,
    /// The node asked and hasn't had its state yet: a new server may not be in the world yet.
    asked: bool,
}

impl Control {
    async fn run(mut self, mut ws: WebSocket) {
        let start = Instant::now();
        let mut ping = tokio::time::interval_at(start + PING_EVERY, PING_EVERY);
        let mut recheck = tokio::time::interval_at(start + RECHECK_TOKEN, RECHECK_TOKEN);
        let mut again = tokio::time::interval_at(start + LOOK_AGAIN, LOOK_AGAIN);
        again.set_missed_tick_behavior(MissedTickBehavior::Delay);
        let mut moved = self.state.world.watch();
        moved.mark_unchanged();
        let mut heard = start;
        loop {
            // Whether to keep the socket.
            let keep = tokio::select! {
                _ = ping.tick() => {
                    if heard.elapsed() >= SILENT_FOR {
                        break;
                    }
                    socket::write(&mut ws, Message::Ping(Bytes::new())).await
                }
                _ = recheck.tick() => {
                    self.token_stands().await
                }
                changed = moved.changed() => {
                    if changed.is_err() {
                        break;
                    }
                    self.push(&mut ws).await
                }
                _ = again.tick() => self.push(&mut ws).await,
                received = ws.recv() => {
                    heard = Instant::now();
                    self.state.store.presence().heard_node(self.server, store::now());
                    match received {
                        Some(Ok(Message::Text(text))) => self.receive(&mut ws, text.as_bytes()).await,
                        Some(Ok(Message::Binary(bytes))) => self.receive(&mut ws, &bytes).await,
                        Some(Ok(Message::Close(_)) | Err(_)) | None => false,
                        Some(Ok(_)) => true,
                    }
                }
            };
            if !keep {
                break;
            }
        }
    }

    /// A failed check is no reason to hang up.
    async fn token_stands(&self) -> bool {
        match agents::get(self.state.store.read(), self.token.id).await {
            Ok(token) => token.is_some_and(|t| t.revoked_at.is_none()),
            Err(_) => true,
        }
    }

    async fn receive(&mut self, ws: &mut WebSocket, raw: &[u8]) -> bool {
        let Ok(NodeMessage::Have { revision }) = serde_json::from_slice(raw) else {
            return true;
        };
        self.asked = true;
        self.sent = None;
        let Some(desired) = self.desired().await else {
            return true;
        };
        self.asked = false;
        if revision.as_deref() == Some(desired.revision.as_str()) {
            self.sent = Some(desired);
            return true;
        }
        let kept = send(ws, &ControlMessage::Desired(Box::new(desired.clone()))).await;
        self.sent = Some(desired);
        kept
    }

    /// Sends what moved, if anything did.
    async fn push(&mut self, ws: &mut WebSocket) -> bool {
        if self.sent.is_none() && !self.asked {
            return true;
        }
        if self.state.world.now().server(self.server).is_none() {
            // Its server was removed: the node keeps what it runs.
            return self.asked;
        }
        let Some(desired) = self.desired().await else {
            return true;
        };
        let message = match &self.sent {
            Some(sent) if sent.revision == desired.revision => return true,
            Some(sent) => ControlMessage::Change(Box::new(desired.change_from(sent))),
            None => ControlMessage::Desired(Box::new(desired.clone())),
        };
        self.asked = false;
        let kept = send(ws, &message).await;
        self.sent = Some(desired);
        kept
    }

    /// None while the world doesn't have the server, or its state can't be built now.
    async fn desired(&self) -> Option<Desired> {
        let world = self.state.world.now();
        let server = world.server(self.server)?;
        let presence = self.state.store.presence();
        match desired_for(
            &world,
            &self.state.store,
            presence,
            &self.state.vault,
            server,
            self.state.started,
        )
        .await
        {
            Ok(desired) => desired,
            Err(err) => {
                warn(self.server, &err);
                None
            }
        }
    }
}

fn warn(server: Uuid, err: &DesiredError) {
    tracing::warn!(server_id = %server, error = report(err), "control: desired state");
}

async fn send(ws: &mut WebSocket, message: &ControlMessage) -> bool {
    let Ok(text) = serde_json::to_string(message) else {
        return true;
    };
    socket::write(ws, Message::Text(text.into())).await
}
