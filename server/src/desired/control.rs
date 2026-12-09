//! A node's one socket. The node says which desired state it holds; it gets the whole state when
//! that isn't the current one, then a [`Change`] whenever its state moves. Every message or pong
//! from it marks it heard. The agent's live line shares it: see [`super::link`].
//!
//! [`Change`]: meridian_proto::node::control::Change

use std::time::Duration;
use uuid::Uuid;

use axum::extract::State;
use axum::extract::ws::{WebSocketUpgrade, rejection::WebSocketUpgradeRejection};
use axum::http::{HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use meridian_proto::node::Desired;
use meridian_proto::node::control::{CONTROL_PROTOCOL, MAX_CONTROL_BYTES, ToNode};
use meridian_proto::runtime::report;

use super::{DesiredError, desired_for, link};
use crate::agents::{self, AgentToken};
use crate::api::AppState;
use crate::join;
use crate::servers;
use crate::store;

pub(super) const RECHECK_TOKEN: Duration = Duration::from_mins(1);
/// Desired state also moves with time: drops expire and a quiet node's units leave the routes.
pub(super) const LOOK_AGAIN: Duration = Duration::from_secs(30);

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
        .on_upgrade(move |ws| link::run(Control::new(state, token, server), ws))
}

/// What a [`Control`] wants sent after a pass.
pub(super) enum Push {
    Nothing,
    Send(ToNode),
    /// Its server was removed and the node wasn't waiting for anything: let it go.
    Close,
}

pub(super) struct Control {
    pub(super) state: AppState,
    pub(super) token: AgentToken,
    pub(super) server: Uuid,
    /// What the node holds, as far as this socket knows.
    sent: Option<Desired>,
    /// The node asked and hasn't had its state yet: a new server may not be in the world yet.
    asked: bool,
}

impl Control {
    fn new(state: AppState, token: AgentToken, server: Uuid) -> Self {
        Self {
            state,
            token,
            server,
            sent: None,
            asked: false,
        }
    }

    /// What marks the node heard where the rest of this isn't.
    pub(super) fn hearer(&self) -> Hearer {
        Hearer {
            state: self.state.clone(),
            server: self.server,
        }
    }

    /// A failed check is no reason to hang up.
    pub(super) async fn token_stands(&self) -> bool {
        match agents::get(self.state.store.read(), self.token.id).await {
            Ok(token) => token.is_some_and(|t| t.revoked_at.is_none()),
            Err(_) => true,
        }
    }

    /// The node says which revision it holds.
    pub(super) async fn have(&mut self, revision: Option<String>) -> Push {
        self.asked = true;
        self.sent = None;
        let Some(desired) = self.desired().await else {
            return Push::Nothing;
        };
        self.asked = false;
        if revision.as_deref() == Some(desired.revision.as_str()) {
            self.sent = Some(desired);
            return Push::Nothing;
        }
        let message = ToNode::Desired(Box::new(desired.clone()));
        self.sent = Some(desired);
        Push::Send(message)
    }

    /// What moved, if anything did.
    pub(super) async fn push(&mut self) -> Push {
        if self.sent.is_none() && !self.asked {
            return Push::Nothing;
        }
        if self.state.world.now().server(self.server).is_none() {
            // Its server was removed: the node keeps what it runs.
            return if self.asked {
                Push::Nothing
            } else {
                Push::Close
            };
        }
        let Some(desired) = self.desired().await else {
            return Push::Nothing;
        };
        let message = match &self.sent {
            Some(sent) if sent.revision == desired.revision => return Push::Nothing,
            Some(sent) => ToNode::Change(Box::new(desired.change_from(sent))),
            None => ToNode::Desired(Box::new(desired.clone())),
        };
        self.asked = false;
        self.sent = Some(desired);
        Push::Send(message)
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

/// Marks the node heard: any message or pong from it.
pub(super) struct Hearer {
    state: AppState,
    server: Uuid,
}

impl Hearer {
    pub(super) fn heard(&self) {
        self.state
            .store
            .presence()
            .heard_node(self.server, store::now());
    }
}

fn warn(server: Uuid, err: &DesiredError) {
    tracing::warn!(server_id = %server, error = report(err), "control: desired state");
}
