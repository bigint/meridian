//! Serves the router on a listener with the limits `axum::serve` can't set:
//! a client gets 10 seconds to send a request's headers, and at shutdown the
//! requests still running are cut off once the drain's time is up, before
//! the store closes under them.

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

/// How long a client has to send a request's headers, the first or the
/// next on a keep-alive connection; an idle one is closed after it.
const HEADER_READ_TIMEOUT: Duration = Duration::from_secs(10);
/// The pause after a failed accept, most likely out of file descriptors.
const ACCEPT_BACKOFF: Duration = Duration::from_millis(100);

/// Serves `app` on `listener` until `stop`, then lets the requests in
/// flight finish for up to `grace` and cuts off the rest. Upgraded
/// connections (`WebSocket`s) are their handlers' to close, not the drain's.
pub async fn serve(listener: TcpListener, app: Router, stop: CancellationToken, grace: Duration) {
    // HTTP/1 only: Tailscale Funnel, Vite's dev proxy and the probes speak it.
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
        let service = service_fn(move |request: Request<Incoming>| app.clone().oneshot(request));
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
