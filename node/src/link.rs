//! The node's one socket to Meridian, the control socket. Down it come the desired state,
//! which this publishes for the pass, and the live line's leases; up go the revision held and the
//! live line's frames. A change that doesn't fit asks for the whole state again. Nothing it holds
//! is saved: after a restart it asks for the whole state.

use std::sync::Arc;
use std::time::Duration;

use futures_util::StreamExt as _;
use meridian_proto::node::Desired;
use meridian_proto::node::control::{
    CONTROL_PATH, CONTROL_PROTOCOL, FromNode, MAX_CONTROL_BYTES, SILENT_FOR, ToNode,
};
use meridian_proto::tls::TlsError;
use tokio::sync::watch;
use tokio::time::{Instant, sleep, sleep_until};
use tokio_util::sync::CancellationToken;

use crate::agent::{LineEnd, TailRequest, is_container_id};
use crate::meridian;
use crate::ws::{self, Backoff, Dialer, Socket, WsError};

const BACKOFF_BASE: Duration = Duration::from_secs(1);
const BACKOFF_MAX: Duration = Duration::from_secs(30);
/// Meridian knows a machine once its first snapshot lands, 15 s apart by default.
const HELLO_AGAIN: Duration = Duration::from_secs(10);
const MAX_BACKLOG: u32 = 1000;

pub type Latest = watch::Receiver<Option<Arc<Desired>>>;

#[derive(Debug, thiserror::Error)]
enum LinkError {
    #[error(transparent)]
    Ws(#[from] WsError),
    #[error("nothing from Meridian for {}s", SILENT_FOR.as_secs())]
    Silent,
    #[error("refused by Meridian: the token was revoked")]
    Refused,
}

impl LinkError {
    fn refused(&self) -> bool {
        match self {
            Self::Refused => true,
            Self::Ws(err) => err.refused(),
            Self::Silent => false,
        }
    }
}

pub struct Link {
    dialer: Dialer,
    hello: String,
    held: Option<Desired>,
    latest: watch::Sender<Option<Arc<Desired>>>,
    line: LineEnd,
}

/// Where a session stands.
#[derive(Default)]
struct Session {
    /// Waiting for the whole state: changes until then don't fit what is held.
    asked: bool,
    /// Meridian took the hello: live frames may go.
    ready: bool,
    /// When to say hello again, after Meridian didn't know this machine.
    hello_at: Option<Instant>,
}

impl Link {
    pub fn new(
        server: &meridian::Config,
        machine_id: &str,
        live: LineEnd,
    ) -> Result<(Self, Latest), TlsError> {
        let (latest, latest_rx) = watch::channel(None);
        let link = Self {
            dialer: Dialer::new(server, CONTROL_PATH, CONTROL_PROTOCOL, MAX_CONTROL_BYTES)?,
            hello: encode(&FromNode::Hello {
                machine_id: machine_id.to_owned(),
            }),
            held: None,
            latest,
            line: live,
        };
        Ok((link, latest_rx))
    }

    pub async fn run(mut self, shutdown: CancellationToken) {
        let mut backoff = Backoff::new("link", "node", BACKOFF_BASE, BACKOFF_MAX);
        while !shutdown.is_cancelled() {
            let mut heard = false;
            let err = self.session(&shutdown, &mut heard).await;
            self.line.ready.send_replace(false);
            if shutdown.is_cancelled() {
                return;
            }
            // A session that heard from Meridian resets the backoff.
            let delay = backoff.after(&err, err.refused(), heard);
            self.pause(&shutdown, delay).await;
        }
    }

    /// Drops what the live line hands over meanwhile: it would be stale by then.
    async fn pause(&mut self, shutdown: &CancellationToken, delay: Duration) {
        let wake = sleep(delay);
        tokio::pin!(wake);
        loop {
            tokio::select! {
                () = shutdown.cancelled() => return,
                () = &mut wake => return,
                Some(_) = self.line.frames.recv() => {}
            }
        }
    }

    async fn session(&mut self, shutdown: &CancellationToken, heard: &mut bool) -> LinkError {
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
    ) -> LinkError {
        let revision = self.held.as_ref().map(|held| held.revision.clone());
        let mut session = Session {
            asked: revision.is_none(),
            ..Session::default()
        };
        if let Err(err) = ws::send(socket, encode(&FromNode::Have { revision })).await {
            return err.into();
        }
        if let Err(err) = ws::send(socket, self.hello.clone()).await {
            return err.into();
        }
        let mut silent_until = Instant::now() + SILENT_FOR;
        loop {
            // What Meridian says comes before what the live line hands over.
            tokio::select! {
                biased;
                () = shutdown.cancelled() => return WsError::Shutdown.into(),
                message = socket.next() => {
                    let text = match ws::text(message) {
                        Err(err) => return err.into(),
                        Ok(text) => text,
                    };
                    // Any message, pings included, shows Meridian is alive.
                    *heard = true;
                    silent_until = Instant::now() + SILENT_FOR;
                    let Some(text) = text else { continue };
                    if let Err(err) = self.handle(socket, &text, &mut session).await {
                        return err;
                    }
                }
                () = sleep_until(silent_until) => return LinkError::Silent,
                () = sleep_until(session.hello_at.unwrap_or(silent_until)), if session.hello_at.is_some() => {
                    session.hello_at = None;
                    if let Err(err) = ws::send(socket, self.hello.clone()).await {
                        return err.into();
                    }
                }
                Some(frame) = self.line.frames.recv() => {
                    // Frames from before Meridian took the hello are stale.
                    if session.ready && let Err(err) = ws::send(socket, frame).await {
                        return err.into();
                    }
                }
            }
        }
    }

    /// Ignores what doesn't parse: a newer Meridian may send what this node doesn't know.
    async fn handle(
        &mut self,
        socket: &mut Socket,
        text: &str,
        session: &mut Session,
    ) -> Result<(), LinkError> {
        let Ok(message) = serde_json::from_str::<ToNode>(text) else {
            return Ok(());
        };
        let next = match message {
            ToNode::Desired(desired) => Some(*desired),
            ToNode::Change(_) if session.asked => return Ok(()),
            ToNode::Change(change) => self.held.as_ref().and_then(|held| held.changed(*change)),
            ToNode::Ready => {
                if !session.ready {
                    session.ready = true;
                    self.line.ready.send_replace(true);
                    tracing::info!("live line ready");
                }
                return Ok(());
            }
            ToNode::Rejected => {
                if session.hello_at.is_none() {
                    tracing::info!(
                        "meridian doesn't know this machine yet; saying hello again soon"
                    );
                    session.hello_at = Some(Instant::now() + HELLO_AGAIN);
                }
                return Ok(());
            }
            ToNode::Refused => return Err(LinkError::Refused),
            // Leases count only once the hello is taken, and never wait: the next renewal does the job.
            ToNode::Watch { seconds } => {
                if session.ready && self.line.watches.try_send(seconds).is_err() {
                    tracing::debug!("watch dropped: the sampler is busy");
                }
                return Ok(());
            }
            ToNode::Tail {
                container,
                seconds,
                backlog,
            } => {
                if session.ready && is_container_id(&container) {
                    let tail = TailRequest {
                        container,
                        seconds,
                        backlog: backlog.min(MAX_BACKLOG),
                    };
                    if self.line.tails.try_send(tail).is_err() {
                        tracing::debug!("tail dropped: the tailer is busy");
                    }
                }
                return Ok(());
            }
            ToNode::Ping => return Ok(()),
        };
        let Some(next) = next else {
            tracing::warn!("a change didn't fit the desired state held: asking for all of it");
            session.asked = true;
            ws::send(socket, encode(&FromNode::Have { revision: None })).await?;
            return Ok(());
        };
        session.asked = false;
        self.latest.send_replace(Some(Arc::new(next.clone())));
        self.held = Some(next);
        Ok(())
    }
}

/// Strings and numbers only: it always serializes.
fn encode(message: &FromNode) -> String {
    serde_json::to_string(message).unwrap_or_default()
}
