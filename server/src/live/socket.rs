//! What agent lines and page streams share: the Origin check before an
//! upgrade, and writing an outbox to its socket.

use std::time::Duration;

use axum::extract::ws::{Message, Utf8Bytes, WebSocket};
use axum::http::{HeaderMap, StatusCode, header};
use axum::response::{IntoResponse, Response};
use tokio::sync::mpsc;

/// How long one message may take to write before the line is given up.
const WRITE_TIMEOUT: Duration = Duration::from_secs(10);
/// How long each queued message may take to write at hang-up.
const FLUSH_TIMEOUT: Duration = Duration::from_secs(1);

/// A plain-text error, as a refused stream answers before the upgrade.
pub fn plain(status: StatusCode, text: &'static str) -> Response {
    (
        status,
        [(header::CONTENT_TYPE, "text/plain; charset=utf-8")],
        text,
    )
        .into_response()
}

/// Refuses a cross-site upgrade: a browser's `Origin` must name this host,
/// so another site can't open a stream with the user's cookie. Requests
/// without an `Origin` (agents, tools) pass.
pub fn check_origin(headers: &HeaderMap) -> Result<(), Response> {
    let Some(origin) = headers.get(header::ORIGIN) else {
        return Ok(());
    };
    let host = headers
        .get(header::HOST)
        .and_then(|h| h.to_str().ok())
        .unwrap_or_default();
    let allowed = origin
        .to_str()
        .ok()
        .and_then(|o| url::Url::parse(o).ok())
        .and_then(|url| {
            let name = url.host_str()?.to_owned();
            Some(match url.port() {
                Some(port) => format!("{name}:{port}"),
                None => name,
            })
        })
        .is_some_and(|origin_host| origin_host.eq_ignore_ascii_case(host));
    if allowed {
        Ok(())
    } else {
        Err(plain(StatusCode::FORBIDDEN, "Forbidden\n"))
    }
}

/// Writes one message, and says whether it went: an error or a stall means
/// the line is dead.
pub async fn write(ws: &mut WebSocket, message: Message) -> bool {
    matches!(
        tokio::time::timeout(WRITE_TIMEOUT, ws.send(message)).await,
        Ok(Ok(()))
    )
}

/// Writes what the outbox still holds (a refusal, say), briefly, before the
/// line closes.
pub async fn flush(ws: &mut WebSocket, outbox: &mut mpsc::Receiver<Utf8Bytes>) {
    while let Ok(message) = outbox.try_recv() {
        let sent = tokio::time::timeout(FLUSH_TIMEOUT, ws.send(Message::Text(message))).await;
        if !matches!(sent, Ok(Ok(()))) {
            return;
        }
    }
}
