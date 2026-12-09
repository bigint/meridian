use std::time::Duration;

use futures_util::StreamExt as _;
use meridian_proto::agent::line::{Hello, LINE_PATH, LINE_PROTOCOL, ServerMessage};
use meridian_proto::tls::TlsError;
use tokio::sync::{mpsc, watch};
use tokio::time::{Instant, sleep, sleep_until};
use tokio_util::sync::CancellationToken;

use super::outbox::Outbox;
use crate::agent::config::Config;
use crate::agent::containers::is_container_id;
use crate::meridian;
use crate::ws::{self, Backoff, Dialer, Socket, WsError};

/// Meridian pings every 3 s, so this much silence means the line is dead.
const READ_TIMEOUT: Duration = Duration::from_secs(10);
const CONFIRM_TIMEOUT: Duration = Duration::from_secs(15);
const BACKOFF_BASE: Duration = Duration::from_secs(5);
const BACKOFF_MAX: Duration = Duration::from_secs(60);
const MAX_INBOUND: usize = 1 << 20;
const MAX_BACKLOG: u32 = 1000;

/// Past this, leases are dropped; the next renewal does the job.
const WATCHES_WAITING: usize = 8;
const TAILS_WAITING: usize = 32;
const FRAMES_WAITING: usize = 64;

#[derive(Debug)]
pub struct TailRequest {
    pub container: String,
    pub seconds: u32,
    pub backlog: u32,
}

#[derive(Debug, thiserror::Error)]
pub enum LineError {
    #[error(transparent)]
    Ws(#[from] WsError),
    #[error("refused by Meridian: {0}")]
    Refused(&'static str),
    #[error("meridian doesn't know this server yet")]
    Rejected,
    #[error("meridian didn't answer the hello in time")]
    ConfirmTimeout,
    #[error("no frame from the server before the read timeout")]
    ReadTimeout,
}

impl LineError {
    fn refused(&self) -> bool {
        match self {
            Self::Refused(_) => true,
            Self::Ws(err) => err.refused(),
            _ => false,
        }
    }
}

pub struct Line {
    dialer: Dialer,
    hello: String,
    ready: watch::Sender<bool>,
    frames: mpsc::Receiver<String>,
    watches: mpsc::Sender<u32>,
    tails: mpsc::Sender<TailRequest>,
}

pub struct Leases {
    pub outbox: Outbox,
    pub watches: mpsc::Receiver<u32>,
    pub tails: mpsc::Receiver<TailRequest>,
}

impl Line {
    pub fn new(config: &Config, server: &meridian::Config) -> Result<(Self, Leases), TlsError> {
        // Strings only: it always serializes.
        let hello = serde_json::to_string(&Hello {
            machine_id: config.machine_id.clone(),
        })
        .unwrap_or_default();
        let (ready, ready_rx) = watch::channel(false);
        let (frames_tx, frames) = mpsc::channel(FRAMES_WAITING);
        let (watches, watches_rx) = mpsc::channel(WATCHES_WAITING);
        let (tails, tails_rx) = mpsc::channel(TAILS_WAITING);
        let line = Self {
            dialer: Dialer::new(server, LINE_PATH, LINE_PROTOCOL, MAX_INBOUND)?,
            hello,
            ready,
            frames,
            watches,
            tails,
        };
        let leases = Leases {
            outbox: Outbox::new(ready_rx, frames_tx),
            watches: watches_rx,
            tails: tails_rx,
        };
        Ok((line, leases))
    }

    pub async fn run(mut self, shutdown: CancellationToken) {
        let mut backoff = Backoff::new("live line", "agent", BACKOFF_BASE, BACKOFF_MAX);
        while !shutdown.is_cancelled() {
            let mut confirmed = false;
            let err = self.session(&shutdown, &mut confirmed).await;
            self.ready.send_replace(false);
            if shutdown.is_cancelled() {
                return;
            }
            // A session that got as far as ready resets the backoff.
            let delay = backoff.after(&err, err.refused(), confirmed);
            self.pause(&shutdown, delay).await;
        }
    }

    async fn pause(&mut self, shutdown: &CancellationToken, delay: Duration) {
        let wake = sleep(delay);
        tokio::pin!(wake);
        loop {
            tokio::select! {
                () = shutdown.cancelled() => return,
                () = &mut wake => return,
                Some(_) = self.frames.recv() => {}
            }
        }
    }

    async fn session(&mut self, shutdown: &CancellationToken, confirmed: &mut bool) -> LineError {
        let mut socket = tokio::select! {
            () = shutdown.cancelled() => return WsError::Shutdown.into(),
            socket = self.dialer.dial() => match socket {
                Ok(socket) => socket,
                Err(err) => return err.into(),
            },
        };
        let err = self.serve(&mut socket, shutdown, confirmed).await;
        ws::close(socket).await;
        err
    }

    async fn serve(
        &mut self,
        socket: &mut Socket,
        shutdown: &CancellationToken,
        confirmed: &mut bool,
    ) -> LineError {
        if let Err(err) = ws::send(socket, self.hello.clone()).await {
            return err.into();
        }
        let confirm_by = Instant::now() + CONFIRM_TIMEOUT;
        let mut silent_until = Instant::now() + READ_TIMEOUT;
        loop {
            tokio::select! {
                () = shutdown.cancelled() => return WsError::Shutdown.into(),
                () = sleep_until(confirm_by), if !*confirmed => return LineError::ConfirmTimeout,
                () = sleep_until(silent_until) => return LineError::ReadTimeout,
                Some(frame) = self.frames.recv() => {
                    // Frames from before this session was ready are stale.
                    if *confirmed && let Err(err) = ws::send(socket, frame).await {
                        return err.into();
                    }
                }
                message = socket.next() => {
                    // Any message, pings included, shows Meridian is alive.
                    silent_until = Instant::now() + READ_TIMEOUT;
                    let text = match ws::text(message) {
                        Err(err) => return err.into(),
                        Ok(None) => continue,
                        Ok(Some(text)) => text,
                    };
                    if let Err(err) = self.handle(&text, confirmed) {
                        return err;
                    }
                }
            }
        }
    }

    /// Ignores what doesn't parse: a newer Meridian may send what this agent doesn't know.
    fn handle(&self, text: &str, confirmed: &mut bool) -> Result<(), LineError> {
        let Ok(message) = serde_json::from_str::<ServerMessage>(text) else {
            return Ok(());
        };
        match message {
            ServerMessage::Ready => {
                if !*confirmed {
                    *confirmed = true;
                    self.ready.send_replace(true);
                    tracing::info!("live line ready");
                }
            }
            ServerMessage::Rejected => return Err(LineError::Rejected),
            ServerMessage::Refused => return Err(LineError::Refused("the token was revoked")),
            // Leases count only once the hello is taken, and never wait: the next renewal does the job.
            ServerMessage::Watch { seconds } if *confirmed => {
                if self.watches.try_send(seconds).is_err() {
                    tracing::debug!("watch dropped: the sampler is busy");
                }
            }
            ServerMessage::Tail {
                container,
                seconds,
                backlog,
            } if *confirmed && is_container_id(&container) => {
                let tail = TailRequest {
                    container,
                    seconds,
                    backlog: backlog.min(MAX_BACKLOG),
                };
                if self.tails.try_send(tail).is_err() {
                    tracing::debug!("tail dropped: the tailer is busy");
                }
            }
            ServerMessage::Ping | ServerMessage::Watch { .. } | ServerMessage::Tail { .. } => {}
        }
        Ok(())
    }
}
