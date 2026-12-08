//! Sets what `axum::serve` can't: a header read timeout and a hard cut-off after the drain.

use std::time::Duration;

use axum::Router;
use hyper::Request;
use hyper::body::Incoming;
use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper_util::rt::{TokioIo, TokioTimer};
use tokio::net::TcpListener;
use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;
use tower::ServiceExt as _;

const HEADER_READ_TIMEOUT: Duration = Duration::from_secs(10);
// Most likely out of file descriptors.
const ACCEPT_BACKOFF: Duration = Duration::from_millis(100);

// Upgraded connections (WebSockets) are their handlers' to close, not the drain's.
pub async fn serve(listener: TcpListener, app: Router, stop: CancellationToken, grace: Duration) {
    // HTTP/1 only: the HTTPS in front, Vite's dev proxy and the probes speak it.
    let mut builder = http1::Builder::new();
    builder
        .timer(TokioTimer::new())
        .header_read_timeout(HEADER_READ_TIMEOUT);
    let conns = TaskTracker::new();
    let cut = CancellationToken::new();
    loop {
        let (stream, peer) = tokio::select! {
            () = stop.cancelled() => break,
            accepted = listener.accept() => match accepted {
                Ok(accepted) => accepted,
                Err(err) => {
                    tracing::warn!(error = %err, "accept failed");
                    tokio::time::sleep(ACCEPT_BACKOFF).await;
                    continue;
                }
            },
        };
        // Best effort: Nagle only adds latency.
        let _ = stream.set_nodelay(true);

        let app = app.clone();
        let service = service_fn(move |mut request: Request<Incoming>| {
            // Where a server reports from, when nothing in front says otherwise.
            request
                .extensions_mut()
                .insert(axum::extract::ConnectInfo(peer));
            app.clone().oneshot(request)
        });
        let conn = builder
            .serve_connection(TokioIo::new(stream), service)
            .with_upgrades();
        let stop = stop.clone();
        let cut = cut.clone();
        conns.spawn(async move {
            tokio::pin!(conn);
            let served = tokio::select! {
                served = conn.as_mut() => served,
                () = stop.cancelled() => {
                    conn.as_mut().graceful_shutdown();
                    tokio::select! {
                        served = conn => served,
                        () = cut.cancelled() => Ok(()),
                    }
                }
            };
            if let Err(err) = served {
                tracing::debug!(%peer, error = %err, "connection ended with an error");
            }
        });
    }
    drop(listener);
    conns.close();
    if tokio::time::timeout(grace, conns.wait()).await.is_err() {
        cut.cancel();
        tracing::warn!("requests were still running; cut them off");
    }
}
