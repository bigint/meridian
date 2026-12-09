use std::time::Duration;

use axum::extract::ws::{Message, Utf8Bytes};
use axum::http::{HeaderMap, StatusCode, header};
use axum::response::{IntoResponse, Response};
use futures_util::{Sink, SinkExt as _};
use tokio::sync::mpsc;

const WRITE_TIMEOUT: Duration = Duration::from_secs(10);
const FLUSH_TIMEOUT: Duration = Duration::from_secs(1);

pub fn plain(status: StatusCode, text: &'static str) -> Response {
    (
        status,
        [(header::CONTENT_TYPE, "text/plain; charset=utf-8")],
        text,
    )
        .into_response()
}

/// So another site, or this one over plain HTTP, can't open a stream with the user's cookie; no Origin means no browser.
pub fn check_origin(headers: &HeaderMap, allowed: &str) -> Result<(), Response> {
    match headers.get(header::ORIGIN) {
        Some(origin) if !origin.as_bytes().eq_ignore_ascii_case(allowed.as_bytes()) => {
            Err(plain(StatusCode::FORBIDDEN, "Forbidden\n"))
        }
        _ => Ok(()),
    }
}

/// A websocket, or the half of one that writes.
pub async fn write<S: Sink<Message> + Unpin>(ws: &mut S, message: Message) -> bool {
    matches!(
        tokio::time::timeout(WRITE_TIMEOUT, ws.send(message)).await,
        Ok(Ok(()))
    )
}

pub async fn flush<S: Sink<Message> + Unpin>(ws: &mut S, outbox: &mut mpsc::Receiver<Utf8Bytes>) {
    while let Ok(message) = outbox.try_recv() {
        let sent = tokio::time::timeout(FLUSH_TIMEOUT, ws.send(Message::Text(message))).await;
        if !matches!(sent, Ok(Ok(()))) {
            return;
        }
    }
}
