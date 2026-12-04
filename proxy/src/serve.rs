//! `meridian-proxy run`: the proxy's listeners and its control socket.
//!
//! | Listener | Trusted | Remote routes |
//! |---|---|---|
//! | `--http` | no | no |
//! | `--https`, with a fallback certificate only | no | no |
//! | `--tunnel`, for this node's Cloudflare Tunnel connector | the connector only | yes |
//! | `--mesh`, for other nodes' proxy | other nodes' proxies only | no |
//!
//! The mesh listener serves only this node's own services, so a request
//! forwarded through a remote route never goes round. Its peers are the
//! addresses meridian-node last set, saved in `peers.json`; a proxy that
//! has none yet trusts no peer there.

use std::convert::Infallible;
use std::fs::Permissions;
use std::io;
use std::net::SocketAddr;
use std::os::unix::fs::PermissionsExt as _;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use hyper::Request;
use hyper::body::Incoming;
use hyper::service::service_fn;
use hyper_util::rt::{TokioExecutor, TokioIo, TokioTimer};
use hyper_util::server::conn::auto;
use hyper_util::server::graceful::GracefulShutdown;
use tokio::net::{TcpListener, UnixListener};
use tokio::task::{JoinError, JoinHandle};
use tokio_rustls::TlsAcceptor;
use tokio_util::sync::CancellationToken;

use crate::access_log::AccessLog;
use crate::cli::RunArgs;
use crate::control::server::{ControlState, router};
use crate::first_bytes::FirstBytes;
use crate::health::HealthClient;
use crate::proxy::{Proxy, upstream_client};
use crate::remote::Remote;
use crate::state::{self, StateError};
use crate::table::Table;
use crate::tls::{self, TlsError};
use crate::trust::{Connector, MeshPeers, Trust};
use meridian_proto::proxy::SHUTDOWN_GRACE;
use meridian_proto::runtime::{VERSION, report};

/// How long a client has to send a request's headers, or to finish a TLS
/// handshake. hyper also holds an idle keep-alive connection to it.
const HEADER_READ_TIMEOUT: Duration = Duration::from_secs(10);
const H2_KEEP_ALIVE_INTERVAL: Duration = Duration::from_secs(30);
/// The pause after a failed accept, most likely out of file descriptors.
const ACCEPT_BACKOFF: Duration = Duration::from_millis(100);

#[derive(Debug, thiserror::Error)]
pub enum ServeError {
    #[error("load state")]
    State(#[from] StateError),
    #[error("fallback certificate")]
    Tls(#[from] TlsError),
    #[error("load fallback certificate")]
    Join(#[from] JoinError),
    #[error("listen on {addr}")]
    Bind { addr: SocketAddr, source: io::Error },
    #[error("control socket {}", path.display())]
    Socket { path: PathBuf, source: io::Error },
    /// The control socket's server ended on its own: meridian-node could
    /// no longer deploy through this proxy.
    #[error("the control socket stopped serving")]
    ControlStopped,
}

/// Serves until `shutdown` is cancelled, then gives connections up to
/// [`SHUTDOWN_GRACE`] and removes the control socket. Should the control
/// socket's server stop first, it shuts down the same way and fails, so
/// its supervisor starts it again.
pub async fn run(
    args: RunArgs,
    log: AccessLog,
    shutdown: CancellationToken,
) -> Result<(), ServeError> {
    // Restored without health checks: the containers may still be starting.
    let table = Arc::new(Table::new());
    for service in state::load_services(&args.state).await? {
        table.swap(service);
    }
    let remote_path = args.state.with_file_name("remote.json");
    let remote = Arc::new(Remote::new());
    remote.set(state::load_remote(&remote_path).await?);
    let peers_path = args.state.with_file_name("peers.json");
    let peers = Arc::new(MeshPeers::new(state::load_peers(&peers_path).await?));

    let tls = match (args.fallback_cert.clone(), args.fallback_key.clone()) {
        (Some(cert), Some(key)) => {
            let config =
                tokio::task::spawn_blocking(move || tls::server_config(&cert, &key)).await??;
            Some(TlsAcceptor::from(config))
        }
        _ => None,
    };

    let control = bind_socket(&args.socket).await?;
    let http = bind(args.http).await?;
    let tunnel = bind(args.tunnel).await?;
    let mesh = bind(args.mesh).await?;
    let https = match tls {
        Some(tls) => Some((bind(args.https).await?, tls)),
        None => None,
    };

    let proxy = Proxy::new(Arc::clone(&table), upstream_client(), log);
    let edge = Arc::new(proxy.clone());
    let tunnel_proxy = Arc::new(
        proxy
            .clone()
            .trusting(Trust::Connector(Connector::default()))
            .with_remote(Arc::clone(&remote)),
    );
    let mesh_proxy = Arc::new(proxy.clone().trusting(Trust::Mesh(Arc::clone(&peers))));
    let https_proxy = Arc::new(proxy.over_tls());

    let control_state = ControlState {
        table,
        remote,
        peers,
        state_path: args.state.clone(),
        remote_path,
        peers_path,
        health: HealthClient::new(),
        changes: Arc::default(),
        services: Arc::default(),
    };
    let mut control = tokio::spawn(
        axum::serve(control, router(control_state))
            .with_graceful_shutdown(shutdown.clone().cancelled_owned())
            .into_future(),
    );

    tracing::info!(
        version = VERSION,
        http = %args.http,
        https = %https.as_ref().map_or_else(|| "off".to_owned(), |_| args.https.to_string()),
        tunnel = %args.tunnel,
        mesh = %args.mesh,
        socket = %args.socket.display(),
        "meridian-proxy started",
    );

    let builder = server_builder();
    let graceful = GracefulShutdown::new();
    // The listeners stop on `shutdown`, or when the control server stops
    // by itself.
    let stop = shutdown.child_token();
    let control_ended = {
        let serving = async {
            tokio::join!(
                accept(http, edge, None, &builder, &graceful, &stop),
                accept(tunnel, tunnel_proxy, None, &builder, &graceful, &stop),
                accept(mesh, mesh_proxy, None, &builder, &graceful, &stop),
                async {
                    if let Some((listener, tls)) = https {
                        accept(listener, https_proxy, Some(tls), &builder, &graceful, &stop).await;
                    }
                },
            );
        };
        tokio::pin!(serving);
        tokio::select! {
            () = &mut serving => None,
            ended = &mut control => {
                stop.cancel();
                serving.await;
                Some(ended)
            }
        }
    };
    // At shutdown it ends beside the listeners; before, it failed.
    let control_failed = control_ended.is_some() && !shutdown.is_cancelled();
    close(graceful, control_ended, control).await;
    match tokio::fs::remove_file(&args.socket).await {
        Err(err) if err.kind() != io::ErrorKind::NotFound => {
            tracing::warn!(error = %report(&err), "remove control socket");
        }
        _ => {}
    }
    if control_failed {
        return Err(ServeError::ControlStopped);
    }
    Ok(())
}

/// Gives open connections up to [`SHUTDOWN_GRACE`] to finish, and waits
/// for the control socket's server, unless it already `ended`.
async fn close(
    graceful: GracefulShutdown,
    ended: Option<Result<io::Result<()>, JoinError>>,
    control: JoinHandle<io::Result<()>>,
) {
    let closed = tokio::time::timeout(SHUTDOWN_GRACE, async {
        graceful.shutdown().await;
        let ended = match ended {
            Some(ended) => ended,
            None => control.await,
        };
        match ended {
            Ok(Ok(())) => {}
            Ok(Err(err)) => tracing::error!(error = %report(&err), "control socket failed"),
            Err(err) => tracing::error!(error = %report(&err), "control socket stopped"),
        }
    })
    .await;
    if closed.is_err() {
        tracing::warn!("connections still open after {SHUTDOWN_GRACE:?}; closing them");
    }
}

fn server_builder() -> auto::Builder<TokioExecutor> {
    let mut builder = auto::Builder::new(TokioExecutor::new());
    builder
        .http1()
        .timer(TokioTimer::new())
        .header_read_timeout(HEADER_READ_TIMEOUT);
    builder
        .http2()
        .timer(TokioTimer::new())
        .keep_alive_interval(H2_KEEP_ALIVE_INTERVAL);
    builder
}

async fn bind(addr: SocketAddr) -> Result<TcpListener, ServeError> {
    TcpListener::bind(addr)
        .await
        .map_err(|source| ServeError::Bind { addr, source })
}

/// Listens on the control socket: its directory created with mode 0755, a
/// stale socket removed, and the socket itself chmodded to 0600.
async fn bind_socket(path: &Path) -> Result<UnixListener, ServeError> {
    let failed = |source| ServeError::Socket {
        path: path.to_owned(),
        source,
    };
    if let Some(dir) = path.parent().filter(|dir| !dir.as_os_str().is_empty()) {
        tokio::fs::DirBuilder::new()
            .recursive(true)
            .mode(0o755)
            .create(dir)
            .await
            .map_err(failed)?;
    }
    match tokio::fs::remove_file(path).await {
        Err(err) if err.kind() != io::ErrorKind::NotFound => return Err(failed(err)),
        _ => {}
    }
    let listener = UnixListener::bind(path).map_err(failed)?;
    tokio::fs::set_permissions(path, Permissions::from_mode(0o600))
        .await
        .map_err(failed)?;
    Ok(listener)
}

/// Accepts connections on `listener` until `shutdown`, serving each with
/// `proxy` on its own task, over TLS when `tls` is set.
async fn accept(
    listener: TcpListener,
    proxy: Arc<Proxy>,
    tls: Option<TlsAcceptor>,
    builder: &auto::Builder<TokioExecutor>,
    graceful: &GracefulShutdown,
    shutdown: &CancellationToken,
) {
    loop {
        let (stream, peer) = tokio::select! {
            () = shutdown.cancelled() => return,
            accepted = listener.accept() => match accepted {
                Ok(accepted) => accepted,
                Err(err) => {
                    tracing::warn!(error = %report(&err), "accept failed");
                    tokio::time::sleep(ACCEPT_BACKOFF).await;
                    continue;
                }
            },
        };
        // Best effort: Nagle only adds latency to a proxy.
        let _ = stream.set_nodelay(true);

        let proxy = Arc::clone(&proxy);
        let builder = builder.clone();
        let watcher = graceful.watcher();
        let tls = tls.clone();
        tokio::spawn(async move {
            let peer = proxy.peer(peer).await;
            let service = service_fn(move |req: Request<Incoming>| {
                let proxy = Arc::clone(&proxy);
                async move { Ok::<_, Infallible>(proxy.handle(req, peer).await) }
            });
            let served = match tls {
                None => {
                    let io = FirstBytes::new(stream, HEADER_READ_TIMEOUT);
                    let conn = builder.serve_connection_with_upgrades(TokioIo::new(io), service);
                    watcher.watch(conn.into_owned()).await
                }
                Some(tls) => {
                    match tokio::time::timeout(HEADER_READ_TIMEOUT, tls.accept(stream)).await {
                        Ok(Ok(stream)) => {
                            let io = FirstBytes::new(stream, HEADER_READ_TIMEOUT);
                            let conn =
                                builder.serve_connection_with_upgrades(TokioIo::new(io), service);
                            watcher.watch(conn.into_owned()).await
                        }
                        // A failed or stalled handshake: nothing to serve.
                        Ok(Err(_)) | Err(_) => return,
                    }
                }
            };
            if let Err(err) = served {
                tracing::debug!(peer = %peer.addr, error = %err, "connection ended with an error");
            }
        });
    }
}
