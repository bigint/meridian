//! A websocket to Meridian, dialed again with backoff whenever it drops: what the node's control
//! socket and the agent's live line share. Each speaks its own protocol over it.

use std::error::Error;
use std::sync::Arc;
use std::time::Duration;

use futures_util::SinkExt as _;
use meridian_proto::duration::format_duration;
use meridian_proto::runtime::report;
use meridian_proto::tls::{self, TlsError};
use tokio::net::TcpStream;
use tokio::time::timeout;
use tokio_tungstenite::tungstenite::client::IntoClientRequest as _;
use tokio_tungstenite::tungstenite::http::header::{
    AUTHORIZATION, HeaderValue, SEC_WEBSOCKET_PROTOCOL, USER_AGENT,
};
use tokio_tungstenite::tungstenite::http::{Request, StatusCode};
use tokio_tungstenite::tungstenite::protocol::frame::coding::CloseCode;
use tokio_tungstenite::tungstenite::protocol::{CloseFrame, WebSocketConfig};
use tokio_tungstenite::tungstenite::{self, Message};
use tokio_tungstenite::{Connector, MaybeTlsStream, WebSocketStream};

use crate::backoff::{MAX_BACKOFF, doubled, jittered, unit};
use crate::meridian;
use crate::node::user_agent;

const DIAL_TIMEOUT: Duration = Duration::from_secs(30);
const WRITE_TIMEOUT: Duration = Duration::from_secs(5);
const GOODBYE_TIMEOUT: Duration = Duration::from_secs(1);

pub type Socket = WebSocketStream<MaybeTlsStream<TcpStream>>;

#[derive(Debug, thiserror::Error)]
pub enum WsError {
    #[error("dial")]
    Dial(#[source] tungstenite::Error),
    #[error("dial: no answer within {}s", DIAL_TIMEOUT.as_secs())]
    DialTimeout,
    #[error("websocket upgrade refused: HTTP {0}")]
    Upgrade(StatusCode),
    #[error("dial: Meridian chose subprotocol {chosen:?}, want {want:?}")]
    Subprotocol { chosen: String, want: &'static str },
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

impl WsError {
    /// Meridian turned the token away: dialing again soon won't change that.
    pub fn refused(&self) -> bool {
        matches!(
            self,
            Self::Upgrade(StatusCode::UNAUTHORIZED | StatusCode::FORBIDDEN)
        )
    }
}

pub struct Dialer {
    endpoint: String,
    token: String,
    protocol: &'static str,
    max_bytes: usize,
    connector: Connector,
}

impl Dialer {
    pub fn new(
        server: &meridian::Config,
        path: &str,
        protocol: &'static str,
        max_bytes: usize,
    ) -> Result<Self, TlsError> {
        let base = server.url.as_str().trim_end_matches('/');
        Ok(Self {
            endpoint: format!("ws{}{path}", base.trim_start_matches("http")),
            token: server.token.clone(),
            protocol,
            max_bytes,
            connector: Connector::Rustls(Arc::new(tls::client_config()?)),
        })
    }

    pub async fn dial(&self) -> Result<Socket, WsError> {
        let request = self.request().map_err(WsError::Dial)?;
        let config = WebSocketConfig::default()
            .max_message_size(Some(self.max_bytes))
            .max_frame_size(Some(self.max_bytes));
        let connect = tokio_tungstenite::connect_async_tls_with_config(
            request,
            Some(config),
            true,
            Some(self.connector.clone()),
        );
        let (socket, response) = match timeout(DIAL_TIMEOUT, connect).await {
            Err(_) => return Err(WsError::DialTimeout),
            Ok(Err(tungstenite::Error::Http(response))) => {
                return Err(WsError::Upgrade(response.status()));
            }
            Ok(Err(err)) => return Err(WsError::Dial(err)),
            Ok(Ok(connected)) => connected,
        };
        let chosen = response
            .headers()
            .get(SEC_WEBSOCKET_PROTOCOL)
            .and_then(|value| value.to_str().ok())
            .unwrap_or_default();
        if chosen != self.protocol {
            return Err(WsError::Subprotocol {
                chosen: chosen.to_owned(),
                want: self.protocol,
            });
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
            HeaderValue::from_static(self.protocol),
        );
        Ok(request)
    }
}

/// The text a message read carries; `None` for a ping or pong, which tungstenite answers.
pub fn text(
    message: Option<Result<Message, tungstenite::Error>>,
) -> Result<Option<String>, WsError> {
    match message {
        None => Err(WsError::Eof),
        Some(Err(err)) => Err(WsError::Socket(err)),
        Some(Ok(Message::Close(frame))) => {
            let (code, reason) = frame.map_or((1000, String::new()), |frame| {
                (u16::from(frame.code), frame.reason.to_string())
            });
            Err(WsError::Closed { code, reason })
        }
        Some(Ok(Message::Text(text))) => Ok(Some(text.to_string())),
        Some(Ok(Message::Binary(bytes))) => Ok(Some(String::from_utf8_lossy(&bytes).into_owned())),
        Some(Ok(_)) => Ok(None),
    }
}

pub async fn send(socket: &mut Socket, text: String) -> Result<(), WsError> {
    match timeout(WRITE_TIMEOUT, socket.send(Message::text(text))).await {
        Err(_) => Err(WsError::WriteTimeout),
        Ok(Err(err)) => Err(WsError::Socket(err)),
        Ok(Ok(())) => Ok(()),
    }
}

/// Says goodbye, but never waits long for it.
pub async fn close(mut socket: Socket) {
    let goodbye = socket.close(Some(CloseFrame {
        code: CloseCode::Normal,
        reason: "".into(),
    }));
    let _ = timeout(GOODBYE_TIMEOUT, goodbye).await;
}

/// How long to wait before dialing again, and the log line that says why.
pub struct Backoff {
    /// Such as "control socket", for the log.
    name: &'static str,
    /// Such as "node", the token's kind, for the log.
    token: &'static str,
    base: Duration,
    max: Duration,
    failures: u32,
}

impl Backoff {
    pub fn new(name: &'static str, token: &'static str, base: Duration, max: Duration) -> Self {
        Self {
            name,
            token,
            base,
            max,
            failures: 0,
        }
    }

    /// A refused token waits the longest; otherwise each failure doubles the wait, and a session
    /// that got anywhere starts it over.
    pub fn after(
        &mut self,
        err: &(dyn Error + 'static),
        refused: bool,
        progressed: bool,
    ) -> Duration {
        if refused {
            self.failures = 0;
            let delay = jittered(MAX_BACKOFF, unit());
            tracing::error!(
                error = report(err),
                retry_in = format_duration(Duration::from_secs(delay.as_secs())),
                "meridian refused the {}; is the {} token valid?",
                self.name,
                self.token,
            );
            return delay;
        }
        if progressed {
            self.failures = 0;
        }
        self.failures = self.failures.saturating_add(1);
        let delay = jittered(doubled(self.base, self.max, self.failures - 1), unit());
        tracing::warn!(
            error = report(err),
            retry_in = format_duration(Duration::from_millis(
                u64::try_from(delay.as_millis()).unwrap_or(u64::MAX)
            )),
            "{} down",
            self.name,
        );
        delay
    }
}
