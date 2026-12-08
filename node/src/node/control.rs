//! The node's one socket to Meridian. It says which desired state it holds, takes the whole state
//! or a change to it, and publishes the latest for the pass. A change that doesn't fit asks for the
//! whole state again. Nothing it holds is saved: after a restart it asks for the whole state.

use std::sync::Arc;
use std::time::Duration;

use futures_util::{SinkExt as _, StreamExt as _};
use meridian_proto::duration::format_duration;
use meridian_proto::node::Desired;
use meridian_proto::node::control::{
    CONTROL_PATH, CONTROL_PROTOCOL, ControlMessage, MAX_CONTROL_BYTES, NodeMessage, SILENT_FOR,
};
use meridian_proto::runtime::report;
use meridian_proto::tls::{self, TlsError};
use tokio::net::TcpStream;
use tokio::sync::watch;
use tokio::time::{sleep, timeout};
use tokio_tungstenite::tungstenite::client::IntoClientRequest as _;
use tokio_tungstenite::tungstenite::http::header::{
    AUTHORIZATION, HeaderValue, SEC_WEBSOCKET_PROTOCOL, USER_AGENT,
};
use tokio_tungstenite::tungstenite::http::{Request, StatusCode};
use tokio_tungstenite::tungstenite::protocol::WebSocketConfig;
use tokio_tungstenite::tungstenite::protocol::frame::coding::CloseCode;
use tokio_tungstenite::tungstenite::{self, Message};
use tokio_tungstenite::{Connector, MaybeTlsStream, WebSocketStream};
use tokio_util::sync::CancellationToken;

use super::user_agent;
use crate::backoff::{MAX_BACKOFF, doubled, jittered, unit};
use crate::meridian;

const DIAL_TIMEOUT: Duration = Duration::from_secs(30);
const WRITE_TIMEOUT: Duration = Duration::from_secs(5);
const BACKOFF_BASE: Duration = Duration::from_secs(1);
const BACKOFF_MAX: Duration = Duration::from_secs(30);

type Socket = WebSocketStream<MaybeTlsStream<TcpStream>>;

pub type Latest = watch::Receiver<Option<Arc<Desired>>>;

#[derive(Debug, thiserror::Error)]
enum ControlError {
    #[error("dial")]
    Dial(#[source] tungstenite::Error),
    #[error("dial: no answer within {}s", DIAL_TIMEOUT.as_secs())]
    DialTimeout,
    #[error("websocket upgrade refused: HTTP {0}")]
    Upgrade(StatusCode),
    #[error("dial: server chose subprotocol {0:?}, want {CONTROL_PROTOCOL:?}")]
    Subprotocol(String),
    #[error("nothing from Meridian for {}s", SILENT_FOR.as_secs())]
    Silent,
    #[error("a write didn't finish within {}s", WRITE_TIMEOUT.as_secs())]
    WriteTimeout,
    #[error("Meridian closed the socket: {code} {reason}")]
    Closed { code: u16, reason: String },
    #[error("the connection closed")]
    Eof,
    #[error("websocket")]
    Socket(#[source] tungstenite::Error),
    #[error("shutting down")]
    Shutdown,
}

impl ControlError {
    fn refused(&self) -> bool {
        matches!(
            self,
            Self::Upgrade(StatusCode::UNAUTHORIZED | StatusCode::FORBIDDEN)
        )
    }
}

pub struct Control {
    endpoint: String,
    token: String,
    connector: Connector,
    held: Option<Desired>,
    latest: watch::Sender<Option<Arc<Desired>>>,
}

impl Control {
    pub fn new(server: &meridian::Config) -> Result<(Self, Latest), TlsError> {
        let connector = Connector::Rustls(Arc::new(tls::client_config()?));
        let base = server.url.as_str().trim_end_matches('/');
        let (latest, latest_rx) = watch::channel(None);
        let control = Self {
            endpoint: format!("ws{}{CONTROL_PATH}", base.trim_start_matches("http")),
            token: server.token.clone(),
            connector,
            held: None,
            latest,
        };
        Ok((control, latest_rx))
    }

    pub async fn run(mut self, shutdown: CancellationToken) {
        let mut failures = 0u32;
        while !shutdown.is_cancelled() {
            let mut heard = false;
            let err = self.session(&shutdown, &mut heard).await;
            if shutdown.is_cancelled() {
                return;
            }
            let delay = if err.refused() {
                failures = 0;
                let delay = jittered(MAX_BACKOFF, unit());
                tracing::error!(
                    error = report(&err),
                    retry_in = format_duration(Duration::from_secs(delay.as_secs())),
                    "meridian refused the control socket; is the node token valid?"
                );
                delay
            } else {
                // A session that heard from Meridian resets the backoff.
                if heard {
                    failures = 0;
                }
                failures = failures.saturating_add(1);
                let delay = jittered(doubled(BACKOFF_BASE, BACKOFF_MAX, failures - 1), unit());
                tracing::warn!(
                    error = report(&err),
                    retry_in = format_duration(Duration::from_millis(
                        u64::try_from(delay.as_millis()).unwrap_or(u64::MAX)
                    )),
                    "control socket down"
                );
                delay
            };
            tokio::select! {
                () = shutdown.cancelled() => return,
                () = sleep(delay) => {}
            }
        }
    }

    async fn session(&mut self, shutdown: &CancellationToken, heard: &mut bool) -> ControlError {
        let mut socket = tokio::select! {
            () = shutdown.cancelled() => return ControlError::Shutdown,
            socket = self.dial() => match socket {
                Ok(socket) => socket,
                Err(err) => return err,
            },
        };
        let err = self.serve(&mut socket, shutdown, heard).await;
        // Say goodbye, but never wait long for it.
        let goodbye = socket.close(Some(tungstenite::protocol::CloseFrame {
            code: CloseCode::Normal,
            reason: "".into(),
        }));
        let _ = timeout(Duration::from_secs(1), goodbye).await;
        err
    }

    async fn dial(&self) -> Result<Socket, ControlError> {
        let request = self.request().map_err(ControlError::Dial)?;
        let config = WebSocketConfig::default()
            .max_message_size(Some(MAX_CONTROL_BYTES))
            .max_frame_size(Some(MAX_CONTROL_BYTES));
        let connect = tokio_tungstenite::connect_async_tls_with_config(
            request,
            Some(config),
            true,
            Some(self.connector.clone()),
        );
        let (socket, response) = match timeout(DIAL_TIMEOUT, connect).await {
            Err(_) => return Err(ControlError::DialTimeout),
            Ok(Err(tungstenite::Error::Http(response))) => {
                return Err(ControlError::Upgrade(response.status()));
            }
            Ok(Err(err)) => return Err(ControlError::Dial(err)),
            Ok(Ok(connected)) => connected,
        };
        let chosen = response
            .headers()
            .get(SEC_WEBSOCKET_PROTOCOL)
            .and_then(|value| value.to_str().ok())
            .unwrap_or_default();
        if chosen != CONTROL_PROTOCOL {
            return Err(ControlError::Subprotocol(chosen.to_owned()));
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
        headers.insert(USER_AGENT, value(&user_agent())?);
        headers.insert(
            SEC_WEBSOCKET_PROTOCOL,
            HeaderValue::from_static(CONTROL_PROTOCOL),
        );
        Ok(request)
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
                () = shutdown.cancelled() => return ControlError::Shutdown,
                message = timeout(SILENT_FOR, socket.next()) => message,
            };
            // Any message, pings included, shows Meridian is alive; tungstenite answers pings.
            let text = match message {
                Err(_) => return ControlError::Silent,
                Ok(None) => return ControlError::Eof,
                Ok(Some(Err(err))) => return ControlError::Socket(err),
                Ok(Some(Ok(Message::Close(frame)))) => {
                    let (code, reason) = frame.map_or((1000, String::new()), |frame| {
                        (u16::from(frame.code), frame.reason.to_string())
                    });
                    return ControlError::Closed { code, reason };
                }
                Ok(Some(Ok(Message::Text(text)))) => text.to_string(),
                Ok(Some(Ok(Message::Binary(bytes)))) => {
                    String::from_utf8_lossy(&bytes).into_owned()
                }
                Ok(Some(Ok(_))) => {
                    *heard = true;
                    continue;
                }
            };
            *heard = true;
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
    match timeout(WRITE_TIMEOUT, socket.send(Message::text(text))).await {
        Err(_) => Err(ControlError::WriteTimeout),
        Ok(Err(err)) => Err(ControlError::Socket(err)),
        Ok(Ok(())) => Ok(()),
    }
}
