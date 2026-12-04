//! The live line: the agent's one outbound WebSocket into Meridian,
//! `/agent/live`, JSON messages both ways. The agent says hello with its
//! machine id and Meridian answers ready; from then on Meridian's leases
//! arrive here and the frames the sampler and tailer send go out.

use std::sync::Arc;
use std::time::Duration;

use futures_util::{SinkExt as _, StreamExt as _};
use meridian_proto::agent::line::{Hello, LINE_PATH, LINE_PROTOCOL, ServerMessage};
use meridian_proto::duration::format_duration;
use meridian_proto::pin::{self, TlsError};
use tokio::net::TcpStream;
use tokio::sync::{mpsc, watch};
use tokio::time::{Instant, sleep, sleep_until, timeout};
use tokio_tungstenite::tungstenite::client::IntoClientRequest as _;
use tokio_tungstenite::tungstenite::http::header::{
    AUTHORIZATION, HeaderValue, ORIGIN, SEC_WEBSOCKET_PROTOCOL, USER_AGENT,
};
use tokio_tungstenite::tungstenite::http::{Request, StatusCode};
use tokio_tungstenite::tungstenite::protocol::WebSocketConfig;
use tokio_tungstenite::tungstenite::protocol::frame::coding::CloseCode;
use tokio_tungstenite::tungstenite::{self, Message};
use tokio_tungstenite::{Connector, MaybeTlsStream, WebSocketStream};
use tokio_util::sync::CancellationToken;
use url::Url;

use super::outbox::Outbox;
use crate::agent::backoff::{MAX_BACKOFF, doubled, jittered, unit};
use crate::agent::config::Config;
use crate::agent::containers::is_container_id;
use crate::agent::http::user_agent;
use crate::report::report;

/// Meridian pings every 3 s, so this much silence means the line is dead.
const READ_TIMEOUT: Duration = Duration::from_secs(10);
/// How long a hello may go unanswered.
const CONFIRM_TIMEOUT: Duration = Duration::from_secs(15);
/// Dialing, TLS and the upgrade together.
const DIAL_TIMEOUT: Duration = Duration::from_secs(30);
/// A write that can't finish in this long ends the session.
const WRITE_TIMEOUT: Duration = Duration::from_secs(5);
/// The first retry's delay, doubled per failure up to the most.
const BACKOFF_BASE: Duration = Duration::from_secs(5);
const BACKOFF_MAX: Duration = Duration::from_secs(60);
/// The largest message read from Meridian.
const MAX_INBOUND: usize = 1 << 20;
/// The most past lines one tail may ask for.
pub const MAX_BACKLOG: u32 = 1000;

/// How many leases may wait for their owner before new ones are dropped;
/// the next renewal does the job.
const WATCHES_WAITING: usize = 8;
const TAILS_WAITING: usize = 32;
const FRAMES_WAITING: usize = 64;

type Socket = WebSocketStream<MaybeTlsStream<TcpStream>>;

/// A `tail` lease the line has checked.
#[derive(Debug, Clone)]
pub struct TailRequest {
    /// A full container id.
    pub container: String,
    pub seconds: u32,
    /// 0 to [`MAX_BACKLOG`].
    pub backlog: u32,
}

/// Why a session ended.
#[derive(Debug, thiserror::Error)]
pub enum LineError {
    #[error("dial")]
    Dial(#[source] tungstenite::Error),
    #[error("dial: no answer within {}s", DIAL_TIMEOUT.as_secs())]
    DialTimeout,
    #[error("websocket upgrade refused: HTTP {0}")]
    Upgrade(StatusCode),
    #[error("dial: server chose subprotocol {0:?}, want {LINE_PROTOCOL:?}")]
    Subprotocol(String),
    #[error("refused by Meridian: {0}")]
    Refused(&'static str),
    #[error("meridian doesn't know this server yet")]
    Rejected,
    #[error("meridian didn't answer the hello in time")]
    ConfirmTimeout,
    #[error("no frame from the server before the read timeout")]
    ReadTimeout,
    #[error("a write didn't finish within {}s", WRITE_TIMEOUT.as_secs())]
    WriteTimeout,
    #[error("server closed the websocket: {code} {reason}")]
    Closed { code: u16, reason: String },
    #[error("the connection closed")]
    Eof,
    #[error("websocket")]
    Socket(#[source] tungstenite::Error),
    #[error("shutting down")]
    Shutdown,
}

impl LineError {
    /// Meridian doesn't want this agent: a revoked token, or a refusal. The
    /// line backs off long.
    fn refused(&self) -> bool {
        match self {
            Self::Refused(_) => true,
            Self::Upgrade(status) => {
                matches!(*status, StatusCode::UNAUTHORIZED | StatusCode::FORBIDDEN)
            }
            _ => false,
        }
    }
}

/// The line's own end: what Meridian asks for, and the frames to send.
pub struct Line {
    endpoint: String,
    origin: String,
    token: String,
    hello: String,
    connector: Connector,
    ready: watch::Sender<bool>,
    frames: mpsc::Receiver<String>,
    watches: mpsc::Sender<u32>,
    tails: mpsc::Sender<TailRequest>,
}

/// What the line hands its users: the outbox for frames, and the leases
/// Meridian sends for stats (seconds) and container logs.
pub struct Leases {
    pub outbox: Outbox,
    pub watches: mpsc::Receiver<u32>,
    pub tails: mpsc::Receiver<TailRequest>,
}

impl Line {
    pub fn new(config: &Config) -> Result<(Self, Leases), TlsError> {
        let connector = Connector::Rustls(Arc::new(pin::client_config(config.pin)?));
        // The URL was checked when the configuration was read.
        let origin = Url::parse(&config.url).map_or_else(
            |_| String::new(),
            |url| {
                let host = url.host_str().unwrap_or_default();
                match url.port() {
                    Some(port) => format!("{}://{host}:{port}", url.scheme()),
                    None => format!("{}://{host}", url.scheme()),
                }
            },
        );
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
            endpoint: format!("ws{}{LINE_PATH}", config.url.trim_start_matches("http")),
            origin,
            token: config.token.clone(),
            hello,
            connector,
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

    /// Connects, serves one session at a time and backs off between them,
    /// until `shutdown`.
    pub async fn run(mut self, shutdown: CancellationToken) {
        let mut failures = 0u32;
        while !shutdown.is_cancelled() {
            let mut confirmed = false;
            let err = self.session(&shutdown, &mut confirmed).await;
            self.ready.send_replace(false);
            if shutdown.is_cancelled() {
                return;
            }
            let delay = if err.refused() {
                failures = 0;
                let delay = jittered(MAX_BACKOFF, unit());
                tracing::error!(
                    error = report(&err),
                    retry_in = format_duration(Duration::from_secs(delay.as_secs())),
                    "meridian refused the live line; is the agent token valid?"
                );
                delay
            } else {
                // A session that got as far as ready resets the backoff.
                if confirmed {
                    failures = 0;
                }
                failures = failures.saturating_add(1);
                let delay = jittered(doubled(BACKOFF_BASE, BACKOFF_MAX, failures - 1), unit());
                tracing::warn!(
                    error = report(&err),
                    retry_in = format_duration(round_to_millis(delay)),
                    "live line down"
                );
                delay
            };
            self.pause(&shutdown, delay).await;
        }
    }

    /// Waits `delay` between sessions, dropping any frame sent meanwhile.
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

    /// One pass through dialing, hello and serving; why it ended.
    async fn session(&mut self, shutdown: &CancellationToken, confirmed: &mut bool) -> LineError {
        let mut socket = tokio::select! {
            () = shutdown.cancelled() => return LineError::Shutdown,
            socket = self.dial() => match socket {
                Ok(socket) => socket,
                Err(err) => return err,
            },
        };
        let err = self.serve(&mut socket, shutdown, confirmed).await;
        // Say goodbye, but never wait long for it.
        let goodbye = socket.close(Some(tungstenite::protocol::CloseFrame {
            code: CloseCode::Normal,
            reason: "".into(),
        }));
        let _ = timeout(Duration::from_secs(1), goodbye).await;
        err
    }

    async fn dial(&self) -> Result<Socket, LineError> {
        let request = self.request().map_err(LineError::Dial)?;
        let config = WebSocketConfig::default()
            .max_message_size(Some(MAX_INBOUND))
            .max_frame_size(Some(MAX_INBOUND));
        let connect = tokio_tungstenite::connect_async_tls_with_config(
            request,
            Some(config),
            true,
            Some(self.connector.clone()),
        );
        let (socket, response) = match timeout(DIAL_TIMEOUT, connect).await {
            Err(_) => return Err(LineError::DialTimeout),
            Ok(Err(tungstenite::Error::Http(response))) => {
                return Err(LineError::Upgrade(response.status()));
            }
            Ok(Err(err)) => return Err(LineError::Dial(err)),
            Ok(Ok(connected)) => connected,
        };
        let chosen = response
            .headers()
            .get(SEC_WEBSOCKET_PROTOCOL)
            .and_then(|value| value.to_str().ok())
            .unwrap_or_default();
        if chosen != LINE_PROTOCOL {
            return Err(LineError::Subprotocol(chosen.to_owned()));
        }
        Ok(socket)
    }

    fn request(&self) -> Result<Request<()>, tungstenite::Error> {
        let mut request = self.endpoint.as_str().into_client_request()?;
        let headers = request.headers_mut();
        let value = |text: &str| {
            HeaderValue::from_str(text).map_err(|err| tungstenite::Error::HttpFormat(err.into()))
        };
        headers.insert(AUTHORIZATION, value(&format!("Bearer {}", self.token))?);
        headers.insert(ORIGIN, value(&self.origin)?);
        headers.insert(USER_AGENT, value(&user_agent())?);
        headers.insert(
            SEC_WEBSOCKET_PROTOCOL,
            HeaderValue::from_static(LINE_PROTOCOL),
        );
        Ok(request)
    }

    /// Says hello, then reads Meridian's messages and writes frames until
    /// something ends the session.
    async fn serve(
        &mut self,
        socket: &mut Socket,
        shutdown: &CancellationToken,
        confirmed: &mut bool,
    ) -> LineError {
        if let Err(err) = write(socket, self.hello.clone()).await {
            return err;
        }
        let confirm_by = Instant::now() + CONFIRM_TIMEOUT;
        let mut silent_until = Instant::now() + READ_TIMEOUT;
        loop {
            tokio::select! {
                () = shutdown.cancelled() => return LineError::Shutdown,
                () = sleep_until(confirm_by), if !*confirmed => return LineError::ConfirmTimeout,
                () = sleep_until(silent_until) => return LineError::ReadTimeout,
                Some(frame) = self.frames.recv() => {
                    // Frames from before this session was ready are stale.
                    if *confirmed && let Err(err) = write(socket, frame).await {
                        return err;
                    }
                }
                message = socket.next() => {
                    // Any message, pings included, shows Meridian is alive.
                    silent_until = Instant::now() + READ_TIMEOUT;
                    let text = match message {
                        None => return LineError::Eof,
                        Some(Err(err)) => return LineError::Socket(err),
                        Some(Ok(Message::Close(frame))) => {
                            let (code, reason) = frame.map_or((1000, String::new()), |frame| {
                                (u16::from(frame.code), frame.reason.to_string())
                            });
                            return LineError::Closed { code, reason };
                        }
                        Some(Ok(Message::Text(text))) => text.to_string(),
                        Some(Ok(Message::Binary(bytes))) => {
                            String::from_utf8_lossy(&bytes).into_owned()
                        }
                        Some(Ok(_)) => continue,
                    };
                    if let Err(err) = self.handle(&text, confirmed) {
                        return err;
                    }
                }
            }
        }
    }

    /// Acts on one message from Meridian. Anything that doesn't parse is
    /// ignored: a newer Meridian may send what this agent doesn't know.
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
            // Leases count only once the hello is taken. Neither waits: when
            // its owner is busy the lease is dropped, and the next renewal
            // does the job.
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

async fn write(socket: &mut Socket, text: String) -> Result<(), LineError> {
    match timeout(WRITE_TIMEOUT, socket.send(Message::text(text))).await {
        Err(_) => Err(LineError::WriteTimeout),
        Ok(Err(err)) => Err(LineError::Socket(err)),
        Ok(Ok(())) => Ok(()),
    }
}

/// A wait as the log shows it, like Go's `Round(time.Millisecond)`.
fn round_to_millis(delay: Duration) -> Duration {
    Duration::from_millis(u64::try_from(delay.as_millis()).unwrap_or(u64::MAX))
}
