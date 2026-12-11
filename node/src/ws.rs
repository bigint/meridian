//! The websocket the node's link dials to Meridian.

use std::sync::Arc;
use std::time::Duration;

use futures_util::SinkExt as _;
use meridian_proto::node::control::{CONTROL_PATH, MAX_CONTROL_BYTES};
use meridian_proto::tls::{self, TlsError};
use tokio::net::TcpStream;
use tokio::time::timeout;
use tokio_tungstenite::tungstenite::client::IntoClientRequest as _;
use tokio_tungstenite::tungstenite::http::header::{AUTHORIZATION, HeaderValue, USER_AGENT};
use tokio_tungstenite::tungstenite::http::{Request, StatusCode};
use tokio_tungstenite::tungstenite::protocol::frame::coding::CloseCode;
use tokio_tungstenite::tungstenite::protocol::{CloseFrame, WebSocketConfig};
use tokio_tungstenite::tungstenite::{self, Message};
use tokio_tungstenite::{Connector, MaybeTlsStream, WebSocketStream};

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

/// Dials Meridian's control socket.
pub struct Dialer {
    endpoint: String,
    token: String,
    connector: Connector,
}

impl Dialer {
    pub fn new(server: &meridian::Config) -> Result<Self, TlsError> {
        let base = server.url.as_str().trim_end_matches('/');
        Ok(Self {
            endpoint: format!("ws{}{CONTROL_PATH}", base.trim_start_matches("http")),
            token: server.token.clone(),
            connector: Connector::Rustls(Arc::new(tls::client_config()?)),
        })
    }

    pub async fn dial(&self) -> Result<Socket, WsError> {
        let request = self.request().map_err(WsError::Dial)?;
        let config = WebSocketConfig::default()
            .max_message_size(Some(MAX_CONTROL_BYTES))
            .max_frame_size(Some(MAX_CONTROL_BYTES));
        let connect = tokio_tungstenite::connect_async_tls_with_config(
            request,
            Some(config),
            true,
            Some(self.connector.clone()),
        );
        let (socket, _) = match timeout(DIAL_TIMEOUT, connect).await {
            Err(_) => return Err(WsError::DialTimeout),
            Ok(Err(tungstenite::Error::Http(response))) => {
                return Err(WsError::Upgrade(response.status()));
            }
            Ok(Err(err)) => return Err(WsError::Dial(err)),
            Ok(Ok(connected)) => connected,
        };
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
