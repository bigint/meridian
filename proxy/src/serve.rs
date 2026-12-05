//! `meridian-proxy run`: the proxy's listeners and its control socket.
//!
//! | Listener | Trusted | Remote routes | Services |
//! |---|---|---|---|
//! | `--http` | no | no | `--edge-only`'s, or every one |
//! | `--https`, with a fallback certificate only | no | no | `--edge-only`'s, or every one |
//! | `--tunnel`, for this node's Cloudflare Tunnel connector | the connector only | yes | every one |
//! | `--mesh`, for other nodes' proxy | other nodes' proxies only | no | every one |
//!
//! The control server's proxy publishes its HTTP and HTTPS listeners for
//! Meridian, and runs with `--edge-only meridian`: the services
//! meridian-node routes through it reach visitors through Cloudflare alone.
//!
//! The mesh listener serves only this node's own services, so a request
//! forwarded through a remote route never goes round. Its peers are the
//! addresses meridian-node last set, saved in `peers.json`; a proxy that
//! has none yet trusts no peer there.
//!
//! Client connections are capped as [`Budget`] has it: half for the public
//! listeners, a quarter each for the tunnel and the mesh, so a flood on
//! the public ports can't shut out Cloudflare's traffic or other nodes'.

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
use socket2::{SockRef, TcpKeepalive};
use tokio::io::{AsyncRead, AsyncWrite};
use tokio::net::{TcpListener, UnixListener};
use tokio::sync::Semaphore;
use tokio::task::{JoinError, JoinHandle};
use tokio_rustls::TlsAcceptor;
use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;

use crate::access_log::AccessLog;
use crate::cli::RunArgs;
use crate::control::server::{ControlState, router};
use crate::first_bytes::FirstBytes;
use crate::health::HealthClient;
use crate::idle::{Activity, Tracked};
use crate::limits::{Budget, Slotted, out_of_fds};
use crate::proxy::{Peer, Proxy, upstream_client};
use crate::remote::Remote;
use crate::state::{self, StateError};
use crate::table::Table;
use crate::tls::{self, TlsError};
use crate::trust::{Connector, MeshPeers, Trust};
use meridian_proto::proxy::SHUTDOWN_GRACE;
use meridian_proto::runtime::{VERSION, report};

/// How long a client has to send a request's headers, or to finish a TLS
/// handshake. hyper also holds an idle HTTP/1 keep-alive connection to it.
const HEADER_READ_TIMEOUT: Duration = Duration::from_secs(10);
/// How often an HTTP/2 connection is pinged, so one whose client has
/// vanished is noticed even with a stream open, an SSE one say.
const H2_KEEP_ALIVE_INTERVAL: Duration = Duration::from_secs(30);
/// How long a ping has for its answer before the connection is closed.
const H2_KEEP_ALIVE_TIMEOUT: Duration = Duration::from_secs(20);
/// The streams one HTTP/2 connection may have open at once, each of which
/// may hold a backend connection: the least RFC 9113 recommends, and what
/// browsers expect.
const H2_MAX_CONCURRENT_STREAMS: u32 = 100;
/// How long a connection with no request in flight stays open, as nginx's
/// 75s keep-alive: an HTTP/2 client answering pings would otherwise hold
/// it for ever. An HTTP/1 one is closed sooner, at [`HEADER_READ_TIMEOUT`].
const IDLE_TIMEOUT: Duration = Duration::from_secs(60);
/// TCP keep-alive on client connections: probes after this long silent,
/// then every [`KEEPALIVE_INTERVAL`], so a client that vanished without a
/// word gives back an idle WebSocket's two connections in minutes. A
/// WebSocket that is merely quiet stays open as long as both ends do.
const KEEPALIVE_TIME: Duration = Duration::from_secs(60);
const KEEPALIVE_INTERVAL: Duration = Duration::from_secs(15);
/// The pause after an accept that failed for want of file descriptors, so
/// the loop doesn't spin until some close.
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

    let budget = Budget::raise();
    let control = bind_socket(&args.socket).await?;
    let http = bind(args.http).await?;
    let tunnel = bind(args.tunnel).await?;
    let mesh = bind(args.mesh).await?;
    let https = match tls {
        Some(tls) => Some((bind(args.https).await?, tls)),
        None => None,
    };

    let backends = Arc::new(Semaphore::new(budget.backends));
    let proxy = Proxy::new(Arc::clone(&table), upstream_client(backends), log);
    let listening = Listening::new(budget, shutdown.child_token());
    // The tunnel and mesh listeners serve every service.
    let public = proxy.clone().serving_only(&args.edge_only);
    let edge = Arc::new(public.clone());
    let tunnel_proxy = Arc::new(
        proxy
            .clone()
            .trusting(Trust::Connector(Connector::default()))
            .with_remote(Arc::clone(&remote)),
    );
    let mesh_proxy = Arc::new(proxy.trusting(Trust::Mesh(Arc::clone(&peers))));
    let https_proxy = Arc::new(public.over_tls());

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
        clients = budget.clients,
        backends = budget.backends,
        "meridian-proxy started",
    );

    // The listeners stop on `shutdown`, or when the control server stops
    // by itself; their connections then finish what they have in flight.
    let control_ended = {
        let https = https.map(|(listener, tls)| (listener, https_proxy, tls));
        let serving = listening.serve(
            (http, edge),
            (tunnel, tunnel_proxy),
            (mesh, mesh_proxy),
            https,
        );
        tokio::pin!(serving);
        tokio::select! {
            () = &mut serving => None,
            ended = &mut control => {
                listening.stop.cancel();
                serving.await;
                Some(ended)
            }
        }
    };
    // At shutdown it ends beside the listeners; before, it failed.
    let control_failed = control_ended.is_some() && !shutdown.is_cancelled();
    close(listening.conns, control_ended, control).await;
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

/// Gives open connections, already told to stop, up to [`SHUTDOWN_GRACE`]
/// to finish, and waits for the control socket's server, unless it already
/// `ended`.
async fn close(
    conns: TaskTracker,
    ended: Option<Result<io::Result<()>, JoinError>>,
    control: JoinHandle<io::Result<()>>,
) {
    conns.close();
    let closed = tokio::time::timeout(SHUTDOWN_GRACE, async {
        conns.wait().await;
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
        .keep_alive_interval(H2_KEEP_ALIVE_INTERVAL)
        .keep_alive_timeout(H2_KEEP_ALIVE_TIMEOUT)
        .max_concurrent_streams(H2_MAX_CONCURRENT_STREAMS);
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

/// What every listener shares: how to serve a connection, the connections
/// open, the signal to stop, and the connection slots: half for the public
/// listeners, a quarter each for the tunnel and the mesh.
struct Listening {
    builder: auto::Builder<TokioExecutor>,
    conns: TaskTracker,
    stop: CancellationToken,
    public: Arc<Semaphore>,
    tunnel: Arc<Semaphore>,
    mesh: Arc<Semaphore>,
}

impl Listening {
    fn new(budget: Budget, stop: CancellationToken) -> Self {
        Self {
            builder: server_builder(),
            conns: TaskTracker::new(),
            stop,
            public: Arc::new(Semaphore::new(budget.clients / 2)),
            tunnel: Arc::new(Semaphore::new(budget.clients / 4)),
            mesh: Arc::new(Semaphore::new(budget.clients / 4)),
        }
    }

    /// Serves every listener, each with its proxy, until told to stop.
    async fn serve(
        &self,
        (http, edge): (TcpListener, Arc<Proxy>),
        (tunnel, tunnel_proxy): (TcpListener, Arc<Proxy>),
        (mesh, mesh_proxy): (TcpListener, Arc<Proxy>),
        https: Option<(TcpListener, Arc<Proxy>, TlsAcceptor)>,
    ) {
        tokio::join!(
            self.accept(http, edge, None, Arc::clone(&self.public)),
            self.accept(tunnel, tunnel_proxy, None, Arc::clone(&self.tunnel)),
            self.accept(mesh, mesh_proxy, None, Arc::clone(&self.mesh)),
            async {
                if let Some((listener, proxy, tls)) = https {
                    let slots = Arc::clone(&self.public);
                    self.accept(listener, proxy, Some(tls), slots).await;
                }
            },
        );
    }

    /// Accepts connections on `listener` until told to stop, serving each
    /// with `proxy` on its own task, over TLS when `tls` is set. Each holds
    /// one of `slots` while open; with none free, new clients wait in the
    /// listen backlog.
    async fn accept(
        &self,
        listener: TcpListener,
        proxy: Arc<Proxy>,
        tls: Option<TlsAcceptor>,
        slots: Arc<Semaphore>,
    ) {
        loop {
            let slot = tokio::select! {
                () = self.stop.cancelled() => return,
                slot = Arc::clone(&slots).acquire_owned() => match slot {
                    Ok(slot) => slot,
                    Err(_) => return,
                },
            };
            let (stream, peer) = tokio::select! {
                () = self.stop.cancelled() => return,
                accepted = listener.accept() => match accepted {
                    Ok(accepted) => accepted,
                    Err(err) if out_of_fds(&err) => {
                        tracing::warn!(error = %report(&err), "accept failed");
                        tokio::time::sleep(ACCEPT_BACKOFF).await;
                        continue;
                    }
                    // A client that reset before it was accepted, and the like.
                    Err(err) => {
                        tracing::debug!(error = %report(&err), "accept failed");
                        continue;
                    }
                },
            };
            // Best effort: Nagle only adds latency to a proxy, and a peer
            // that vanished is noticed without keep-alive only on a write.
            let _ = stream.set_nodelay(true);
            let keepalive = TcpKeepalive::new()
                .with_time(KEEPALIVE_TIME)
                .with_interval(KEEPALIVE_INTERVAL);
            let _ = SockRef::from(&stream).set_tcp_keepalive(&keepalive);

            let proxy = Arc::clone(&proxy);
            let builder = self.builder.clone();
            let stop = self.stop.clone();
            let tls = tls.clone();
            // The slot goes with the stream, into a WebSocket it upgrades to.
            let stream = Slotted::new(stream, slot);
            self.conns.spawn(async move {
                let peer = proxy.peer(peer).await;
                let served = match tls {
                    None => {
                        let io = FirstBytes::new(stream, HEADER_READ_TIMEOUT);
                        serve(io, &builder, proxy, peer, &stop).await
                    }
                    Some(tls) => {
                        match tokio::time::timeout(HEADER_READ_TIMEOUT, tls.accept(stream)).await {
                            Ok(Ok(stream)) => {
                                let io = FirstBytes::new(stream, HEADER_READ_TIMEOUT);
                                serve(io, &builder, proxy, peer, &stop).await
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
}

/// Serves one client connection with `proxy` until it closes. It is shut
/// down gracefully on `stop`, or once it has had no request in flight for
/// [`IDLE_TIMEOUT`].
async fn serve<IO>(
    io: IO,
    builder: &auto::Builder<TokioExecutor>,
    proxy: Arc<Proxy>,
    peer: Peer,
    stop: &CancellationToken,
) -> Result<(), Box<dyn std::error::Error + Send + Sync>>
where
    IO: AsyncRead + AsyncWrite + Unpin + Send + 'static,
{
    let activity = Activity::new();
    let service = {
        let activity = Arc::clone(&activity);
        service_fn(move |req: Request<Incoming>| {
            let proxy = Arc::clone(&proxy);
            let in_flight = activity.begin();
            async move {
                let response = proxy.handle(req, peer).await;
                Ok::<_, Infallible>(response.map(|body| Tracked::new(body, in_flight)))
            }
        })
    };
    let conn = builder.serve_connection_with_upgrades(TokioIo::new(io), service);
    tokio::pin!(conn);
    let mut closing = false;
    loop {
        tokio::select! {
            served = conn.as_mut() => return served,
            () = stop.cancelled(), if !closing => {
                closing = true;
                conn.as_mut().graceful_shutdown();
            }
            () = activity.idle_for(IDLE_TIMEOUT), if !closing => {
                closing = true;
                conn.as_mut().graceful_shutdown();
            }
        }
    }
}
