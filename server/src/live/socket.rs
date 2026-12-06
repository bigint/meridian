//! What agent lines and page streams share: refusals before an upgrade, and
//! writing an outbox to its socket; and the pages' Origin check.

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

/// Refuses a cross-site upgrade of a page's stream: a browser's `Origin`
/// must be `allowed`, `MERIDIAN_URL`'s scheme, host and port, so another
/// site (or this one over plain HTTP) can't open a stream with the user's
/// cookie. A request without an `Origin` isn't a browser's, so carries no
/// cookie a site could ride on, and passes.
pub fn check_origin(headers: &HeaderMap, allowed: &str) -> Result<(), Response> {
    match headers.get(header::ORIGIN) {
        Some(origin) if !origin.as_bytes().eq_ignore_ascii_case(allowed.as_bytes()) => {
            Err(plain(StatusCode::FORBIDDEN, "Forbidden\n"))
        }
        _ => Ok(()),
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
