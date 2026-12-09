//! The node's one socket to Meridian. It says which desired state it holds, takes the whole state
//! or a change to it, and publishes the latest for the pass. A change that doesn't fit asks for the
//! whole state again. Nothing it holds is saved: after a restart it asks for the whole state.

use std::sync::Arc;
use std::time::Duration;

use futures_util::StreamExt as _;

use meridian_proto::node::Desired;
use meridian_proto::node::control::{
    CONTROL_PATH, CONTROL_PROTOCOL, ControlMessage, MAX_CONTROL_BYTES, NodeMessage, SILENT_FOR,
};
use meridian_proto::tls::TlsError;
use tokio::sync::watch;
use tokio::time::{sleep, timeout};
use tokio_util::sync::CancellationToken;

use crate::meridian;
use crate::ws::{self, Backoff, Dialer, Socket, WsError};

const BACKOFF_BASE: Duration = Duration::from_secs(1);
const BACKOFF_MAX: Duration = Duration::from_secs(30);

pub type Latest = watch::Receiver<Option<Arc<Desired>>>;

#[derive(Debug, thiserror::Error)]
enum ControlError {
    #[error(transparent)]
    Ws(#[from] WsError),
    #[error("nothing from Meridian for {}s", SILENT_FOR.as_secs())]
    Silent,
}

pub struct Control {
    dialer: Dialer,
    held: Option<Desired>,
    latest: watch::Sender<Option<Arc<Desired>>>,
}

impl Control {
    pub fn new(server: &meridian::Config) -> Result<(Self, Latest), TlsError> {
        let (latest, latest_rx) = watch::channel(None);
        let control = Self {
            dialer: Dialer::new(server, CONTROL_PATH, CONTROL_PROTOCOL, MAX_CONTROL_BYTES)?,
            held: None,
            latest,
        };
        Ok((control, latest_rx))
    }

    pub async fn run(mut self, shutdown: CancellationToken) {
        let mut backoff = Backoff::new("control socket", "node", BACKOFF_BASE, BACKOFF_MAX);
        while !shutdown.is_cancelled() {
            let mut heard = false;
            let err = self.session(&shutdown, &mut heard).await;
            if shutdown.is_cancelled() {
                return;
            }
            let refused = matches!(&err, ControlError::Ws(err) if err.refused());
            // A session that heard from Meridian resets the backoff.
            let delay = backoff.after(&err, refused, heard);
            tokio::select! {
                () = shutdown.cancelled() => return,
                () = sleep(delay) => {}
            }
        }
    }

    async fn session(&mut self, shutdown: &CancellationToken, heard: &mut bool) -> ControlError {
        let mut socket = tokio::select! {
            () = shutdown.cancelled() => return WsError::Shutdown.into(),
            socket = self.dialer.dial() => match socket {
                Ok(socket) => socket,
                Err(err) => return err.into(),
            },
        };
        let err = self.serve(&mut socket, shutdown, heard).await;
        ws::close(socket).await;
        err
    }

    async fn serve(
        &mut self,
        socket: &mut Socket,
        shutdown: &CancellationToken,
        heard: &mut bool,
    ) -> ControlError {
        let revision = self.held.as_ref().map(|held| held.revision.clone());
        // Waiting for the whole state: changes until then don't fit what is held.
        let mut asked = revision.is_none();
        if let Err(err) = have(socket, revision).await {
            return err;
        }
        loop {
            let message = tokio::select! {
                () = shutdown.cancelled() => return WsError::Shutdown.into(),
                message = timeout(SILENT_FOR, socket.next()) => message,
            };
            let Ok(message) = message else {
                return ControlError::Silent;
            };
            // Any message, pings included, shows Meridian is alive.
            let text = match ws::text(message) {
                Err(err) => return err.into(),
                Ok(text) => {
                    *heard = true;
                    let Some(text) = text else { continue };
                    text
                }
            };
            // A newer Meridian may send what this node doesn't know.
            let Ok(message) = serde_json::from_str::<ControlMessage>(&text) else {
                continue;
            };
            let next = match message {
                ControlMessage::Desired(desired) => Some(*desired),
                ControlMessage::Change(_) if asked => continue,
                ControlMessage::Change(change) => {
                    self.held.as_ref().and_then(|held| held.changed(*change))
                }
            };
            let Some(next) = next else {
                tracing::warn!("a change didn't fit the desired state held: asking for all of it");
                asked = true;
                if let Err(err) = have(socket, None).await {
                    return err;
                }
                continue;
            };
            asked = false;
            self.latest.send_replace(Some(Arc::new(next.clone())));
            self.held = Some(next);
        }
    }
}

async fn have(socket: &mut Socket, revision: Option<String>) -> Result<(), ControlError> {
    // Strings only: it always serializes.
    let text = serde_json::to_string(&NodeMessage::Have { revision }).unwrap_or_default();
    Ok(ws::send(socket, text).await?)
}
