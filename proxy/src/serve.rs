//! `meridian-proxy run`: the proxy's listeners and its control socket.
//!
//! | Listener | Trusted | Remote routes | Services |
//! |---|---|---|---|
//! | `:8080`, for this node's Cloudflare Tunnel connector | the connector only | yes | every one |
//! | `:8081`, for other nodes' proxies | other nodes' proxies only | no | every one |
//!
//! The proxy speaks plain HTTP only: HTTPS is the job of Cloudflare, in
//! front. meridian-node publishes none of its ports, so the services reach
//! visitors through Cloudflare alone.
//!
//! The mesh listener serves only this node's own services, so a request
//! forwarded through a remote route never goes round. Its peers are the
//! addresses meridian-node last set, saved in `mesh.json`; a proxy that
//! has none yet trusts no peer there.
//!
//! Both listeners take `SO_REUSEPORT`: during an upgrade the new proxy
//! starts beside the old one in the network both join, takes its share of
//! new connections at once, and the old one stops once the new one
//! answers on the control socket, which the new one binds last, in place
//! of the old one's.
//!
//! Client connections are capped as [`Budget`] has it: three quarters for
//! the tunnel, which carries every visitor that reaches this node, and a
//! quarter for the mesh, so a flood through Cloudflare can't shut out other
//! nodes' traffic, nor theirs this node's own.

use std::convert::Infallible;
use std::fs::Permissions;
use std::io;
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use std::os::unix::fs::{MetadataExt as _, PermissionsExt as _};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use hyper::Request;
use hyper::body::Incoming;
use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper_util::rt::{TokioIo, TokioTimer};
use socket2::{Domain, SockRef, Socket, TcpKeepalive, Type};
use tokio::io::{AsyncRead, AsyncWrite};
use tokio::net::{TcpListener, UnixListener};
use tokio::sync::Semaphore;
use tokio::task::{JoinError, JoinHandle};
use tokio_util::sync::CancellationToken;
use tokio_util::task::TaskTracker;

use crate::access_log::AccessLog;
use crate::control::server::{ControlState, router};
use crate::health::HealthClient;
use crate::limits::{Budget, Slotted, out_of_fds};
use crate::proxy::{Peer, Proxy, upstream_client};
use crate::remote::Remote;
use crate::state::{self, StateError};
use crate::table::Table;
use crate::trace::Region;
use crate::trust::{Connector, MeshPeers, Trust};
use meridian_proto::node::PROXY_PEER_PORT;
use meridian_proto::proxy::{INSTANCE_ENV, SHUTDOWN_GRACE, SOCKET};
use meridian_proto::runtime::{report, version};

/// The listener for this node's Cloudflare Tunnel connector.
const TUNNEL: SocketAddr = SocketAddr::new(IpAddr::V4(Ipv4Addr::UNSPECIFIED), 8080);
/// The listener other nodes forward their remote routes to.
const MESH: SocketAddr = SocketAddr::new(IpAddr::V4(Ipv4Addr::UNSPECIFIED), PROXY_PEER_PORT);
/// How long a client has to send a request's headers, the first or the
/// next on a keep-alive connection; an idle one is closed after it.
const HEADER_READ_TIMEOUT: Duration = Duration::from_secs(10);
/// TCP keep-alive on client connections: probes after this long silent,
/// then every [`KEEPALIVE_INTERVAL`], so a client that vanished without a
/// word gives back an idle WebSocket's two connections in minutes. A
/// WebSocket that is merely quiet stays open as long as both ends do.
const KEEPALIVE_TIME: Duration = Duration::from_secs(60);
const KEEPALIVE_INTERVAL: Duration = Duration::from_secs(15);
/// The pause after an accept that failed for want of file descriptors, so
/// the loop doesn't spin until some close.
const ACCEPT_BACKOFF: Duration = Duration::from_millis(100);
/// How many connections wait to be accepted on a listener, as tokio's own
/// `bind` has it.
const BACKLOG: i32 = 1024;

#[derive(Debug, thiserror::Error)]
pub enum ServeError {
    #[error("load state")]
    State(#[from] StateError),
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
/// [`SHUTDOWN_GRACE`] and removes the control socket, unless a proxy that
/// took over bound it again. Should the control socket's server stop
/// first, it shuts down the same way and fails, so its supervisor starts it
/// again.
pub async fn run(log: AccessLog, shutdown: CancellationToken) -> Result<(), ServeError> {
    // Restored without health checks: the containers may still be starting.
    let table = Arc::new(Table::new());
    for service in state::load_services().await? {
        table.swap(service);
    }
    let mesh = state::load_mesh().await?;
    let remote = Arc::new(Remote::new());
    remote.set(mesh.routes);
    let peers = Arc::new(MeshPeers::new(mesh.peers));
    let region = Arc::new(Region::new(mesh.region.as_deref()));

    let budget = Budget::raise();
    let tunnel = bind(TUNNEL)?;
    let mesh = bind(MESH)?;
    // Last: once it answers here, it takes connections.
    let (control, socket) = bind_socket(Path::new(SOCKET)).await?;

    let backends = Arc::new(Semaphore::new(budget.backends));
    let client = upstream_client(backends);
    let listening = Listening::new(budget, shutdown.child_token());
    let tunnel_proxy = Arc::new(
        Proxy::new(
            Arc::clone(&table),
            Arc::clone(&region),
            client.clone(),
            log.clone(),
            Trust::Connector(Connector::default()),
        )
        .with_remote(Arc::clone(&remote)),
    );
    let mesh_proxy = Arc::new(Proxy::new(
        Arc::clone(&table),
        Arc::clone(&region),
        client,
        log,
        Trust::Mesh(Arc::clone(&peers)),
    ));

    let control_state = ControlState {
        table,
        remote,
        peers,
        region,
        health: HealthClient::new(),
        changes: Arc::default(),
        services: Arc::default(),
        instance: std::env::var(INSTANCE_ENV).unwrap_or_default().into(),
    };
    let mut control = tokio::spawn(
        axum::serve(control, router(control_state))
            .with_graceful_shutdown(shutdown.clone().cancelled_owned())
            .into_future(),
    );

    tracing::info!(
        version = version(),
        tunnel = %TUNNEL,
        mesh = %MESH,
        socket = SOCKET,
        clients = budget.clients,
        backends = budget.backends,
        "meridian-proxy started",
    );

    // The listeners stop on `shutdown`, or when the control server stops
    // by itself; their connections then finish what they have in flight.
    let control_ended = {
        let serving = listening.serve((tunnel, tunnel_proxy), (mesh, mesh_proxy));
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
    remove_socket(Path::new(SOCKET), socket).await;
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

/// HTTP/1 only: Cloudflare's connector and other nodes' proxies speak it.
fn server_builder() -> http1::Builder {
    let mut builder = http1::Builder::new();
    builder
        .timer(TokioTimer::new())
        .header_read_timeout(HEADER_READ_TIMEOUT);
    builder
}

/// Listens on `addr` with `SO_REUSEPORT`, beside a proxy that already
/// does.
fn bind(addr: SocketAddr) -> Result<TcpListener, ServeError> {
    let listen = || -> io::Result<TcpListener> {
        let socket = Socket::new(Domain::for_address(addr), Type::STREAM, None)?;
        socket.set_reuse_address(true)?;
        socket.set_reuse_port(true)?;
        socket.set_nonblocking(true)?;
        socket.bind(&addr.into())?;
        socket.listen(BACKLOG)?;
        TcpListener::from_std(socket.into())
    };
    listen().map_err(|source| ServeError::Bind { addr, source })
}

/// A socket file's device, inode and change time, which tell a proxy's
/// own socket from one bound in its place, should that get the freed
/// inode's number.
type SocketId = (u64, u64, i64, i64);

fn socket_id(meta: &std::fs::Metadata) -> SocketId {
    (meta.dev(), meta.ino(), meta.ctime(), meta.ctime_nsec())
}

/// Listens on the control socket: its directory created with mode 0755,
/// any socket there removed, the old proxy's too, and the socket itself
/// chmodded to 0600. Also returns what tells this socket file from another
/// at the path.
async fn bind_socket(path: &Path) -> Result<(UnixListener, SocketId), ServeError> {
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
    let meta = tokio::fs::metadata(path).await.map_err(failed)?;
    Ok((listener, socket_id(&meta)))
}

/// Removes the control socket at `path` if it is still this proxy's,
/// `ours`: a proxy that took over has bound its own there.
async fn remove_socket(path: &Path, ours: SocketId) {
    let still_ours = tokio::fs::metadata(path)
        .await
        .is_ok_and(|meta| socket_id(&meta) == ours);
    if !still_ours {
        return;
    }
    match tokio::fs::remove_file(path).await {
        Err(err) if err.kind() != io::ErrorKind::NotFound => {
            tracing::warn!(error = %report(&err), "remove control socket");
        }
        _ => {}
    }
}

/// What every listener shares: how to serve a connection, the connections
/// open, the signal to stop, and the connection slots: three quarters for
/// the tunnel, a quarter for the mesh.
struct Listening {
    builder: http1::Builder,
    conns: TaskTracker,
    stop: CancellationToken,
    tunnel: Arc<Semaphore>,
    mesh: Arc<Semaphore>,
}

impl Listening {
    fn new(budget: Budget, stop: CancellationToken) -> Self {
        Self {
            builder: server_builder(),
            conns: TaskTracker::new(),
            stop,
            tunnel: Arc::new(Semaphore::new(budget.clients - budget.clients / 4)),
            mesh: Arc::new(Semaphore::new(budget.clients / 4)),
        }
    }

    /// Serves every listener, each with its proxy, until told to stop.
    async fn serve(
        &self,
        (tunnel, tunnel_proxy): (TcpListener, Arc<Proxy>),
        (mesh, mesh_proxy): (TcpListener, Arc<Proxy>),
    ) {
        tokio::join!(
            self.accept(tunnel, tunnel_proxy, Arc::clone(&self.tunnel)),
            self.accept(mesh, mesh_proxy, Arc::clone(&self.mesh)),
        );
    }

    /// Accepts connections on `listener` until told to stop, serving each
    /// with `proxy` on its own task. Each holds
    /// one of `slots` while open; with none free, new clients wait in the
    /// listen backlog.
    async fn accept(&self, listener: TcpListener, proxy: Arc<Proxy>, slots: Arc<Semaphore>) {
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
            // The slot goes with the stream, into a WebSocket it upgrades to.
            let stream = Slotted::new(stream, slot);
            self.conns.spawn(async move {
                let peer = proxy.peer(peer).await;
                let served = serve(stream, &builder, proxy, peer, &stop).await;
                if let Err(err) = served {
                    tracing::debug!(peer = %peer.addr, error = %err, "connection ended with an error");
                }
            });
        }
    }
}

/// Serves one client connection with `proxy` until it closes, shutting it
/// down gracefully on `stop`.
async fn serve<IO>(
    io: IO,
    builder: &http1::Builder,
    proxy: Arc<Proxy>,
    peer: Peer,
    stop: &CancellationToken,
) -> Result<(), hyper::Error>
where
    IO: AsyncRead + AsyncWrite + Unpin + Send + 'static,
{
    let service = service_fn(move |req: Request<Incoming>| {
        let proxy = Arc::clone(&proxy);
        async move { Ok::<_, Infallible>(proxy.handle(req, peer).await) }
    });
    let conn = builder
        .serve_connection(TokioIo::new(io), service)
        .with_upgrades();
    tokio::pin!(conn);
    tokio::select! {
        served = conn.as_mut() => return served,
        () = stop.cancelled() => conn.as_mut().graceful_shutdown(),
    }
    conn.await
}
