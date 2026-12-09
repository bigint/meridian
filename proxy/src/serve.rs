//! `SO_REUSEPORT` lets a new proxy start beside the old one; it binds the control socket last to take over.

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
use crate::proxy::{Proxy, UpstreamClient, upstream_client};
use crate::remote::Remote;
use crate::state::{self, StateError};
use crate::table::Table;
use crate::trace::Region;
use crate::trust::{Connector, Trust, TrustedPeers};
use meridian_proto::node::PROXY_PEER_PORT;
use meridian_proto::proxy::{INSTANCE_ENV, SHUTDOWN_GRACE, SOCKET};
use meridian_proto::runtime::{report, version};

const TUNNEL: SocketAddr = SocketAddr::new(IpAddr::V4(Ipv4Addr::UNSPECIFIED), 8080);
/// Serves only this node's own services, so a forwarded request never goes round.
const PEERS: SocketAddr = SocketAddr::new(IpAddr::V4(Ipv4Addr::UNSPECIFIED), PROXY_PEER_PORT);
/// Also closes an idle keep-alive connection.
const HEADER_READ_TIMEOUT: Duration = Duration::from_secs(10);
/// So a vanished client gives back an idle WebSocket's two connections in minutes.
const KEEPALIVE_TIME: Duration = Duration::from_secs(60);
const KEEPALIVE_INTERVAL: Duration = Duration::from_secs(15);
/// After an accept fails for want of fds, so the loop doesn't spin.
const ACCEPT_BACKOFF: Duration = Duration::from_millis(100);
/// As tokio's own `bind` has it.
const BACKLOG: i32 = 1024;

#[derive(Debug, thiserror::Error)]
pub enum ServeError {
    #[error("load state")]
    State(#[from] StateError),
    #[error("listen on {addr}")]
    Bind { addr: SocketAddr, source: io::Error },
    #[error("control socket {}", path.display())]
    Socket { path: PathBuf, source: io::Error },
    #[error("the control socket stopped serving")]
    ControlStopped,
}

/// If the control server stops first, it shuts down the same way and fails, so its supervisor restarts it.
pub async fn run(log: AccessLog, shutdown: CancellationToken) -> Result<(), ServeError> {
    let loaded = load().await?;

    let budget = Budget::raise();
    let tunnel = bind(TUNNEL)?;
    let peer = bind(PEERS)?;
    // Last: once it answers here, it takes connections.
    let (control, socket) = bind_socket(Path::new(SOCKET)).await?;

    let backends = Arc::new(Semaphore::new(budget.backends));
    let client = upstream_client(backends);
    let listening = Listening::new(budget, shutdown.child_token());
    let (tunnel_proxy, peer_proxy) = loaded.proxies(client, log);

    let control_state = loaded.control_state();
    let mut control = tokio::spawn(
        axum::serve(control, router(control_state))
            .with_graceful_shutdown(shutdown.clone().cancelled_owned())
            .into_future(),
    );

    tracing::info!(
        version = version(),
        tunnel = %TUNNEL,
        peers = %PEERS,
        socket = SOCKET,
        clients = budget.clients,
        backends = budget.backends,
        "meridian-proxy started",
    );

    // Stop on shutdown or when the control server stops; connections finish what's in flight.
    let control_ended = {
        let serving = listening.serve((tunnel, tunnel_proxy), (peer, peer_proxy));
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

struct Loaded {
    table: Arc<Table>,
    remote: Arc<Remote>,
    peers: Arc<TrustedPeers>,
    region: Arc<Region>,
}

async fn load() -> Result<Loaded, ServeError> {
    // Restored without health checks: the containers may still be starting.
    let table = Arc::new(Table::new());
    for service in state::load_services().await? {
        table.swap(service);
    }
    let peering = state::load_peering().await?;
    let remote = Arc::new(Remote::new());
    remote.set(peering.routes);
    let peers = Arc::new(TrustedPeers::new(peering.peers));
    let region = Arc::new(Region::new(peering.region.as_deref()));
    Ok(Loaded {
        table,
        remote,
        peers,
        region,
    })
}

impl Loaded {
    fn proxies(&self, client: UpstreamClient, log: AccessLog) -> (Arc<Proxy>, Arc<Proxy>) {
        let tunnel_proxy = Arc::new(
            Proxy::new(
                Arc::clone(&self.table),
                Arc::clone(&self.region),
                client.clone(),
                log.clone(),
                Trust::Connector(Connector::default()),
            )
            .with_remote(Arc::clone(&self.remote)),
        );
        let peer_proxy = Arc::new(Proxy::new(
            Arc::clone(&self.table),
            Arc::clone(&self.region),
            client,
            log,
            Trust::Peers(Arc::clone(&self.peers)),
        ));
        (tunnel_proxy, peer_proxy)
    }

    fn control_state(self) -> ControlState {
        ControlState {
            table: self.table,
            remote: self.remote,
            peers: self.peers,
            region: self.region,
            health: HealthClient::new(),
            changes: Arc::default(),
            services: Arc::default(),
            instance: std::env::var(INSTANCE_ENV).unwrap_or_default().into(),
        }
    }
}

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

/// Tells our socket from one bound in its place, should that reuse the inode number.
type SocketId = (u64, u64, i64, i64);

fn socket_id(meta: &std::fs::Metadata) -> SocketId {
    (meta.dev(), meta.ino(), meta.ctime(), meta.ctime_nsec())
}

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

/// A proxy that took over has bound its own there.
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

/// Three quarters of slots for the tunnel, a quarter for other nodes, so a flood can't shut out the other.
struct Listening {
    builder: http1::Builder,
    conns: TaskTracker,
    stop: CancellationToken,
    tunnel: Arc<Semaphore>,
    peers: Arc<Semaphore>,
}

impl Listening {
    fn new(budget: Budget, stop: CancellationToken) -> Self {
        Self {
            builder: server_builder(),
            conns: TaskTracker::new(),
            stop,
            tunnel: Arc::new(Semaphore::new(budget.clients - budget.clients / 4)),
            peers: Arc::new(Semaphore::new(budget.clients / 4)),
        }
    }

    async fn serve(
        &self,
        (tunnel, tunnel_proxy): (TcpListener, Arc<Proxy>),
        (peer, peer_proxy): (TcpListener, Arc<Proxy>),
    ) {
        tokio::join!(
            self.accept(tunnel, tunnel_proxy, Arc::clone(&self.tunnel)),
            self.accept(peer, peer_proxy, Arc::clone(&self.peers)),
        );
    }

    /// With no slot free, new clients wait in the listen backlog.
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
            // Nagle only adds latency here, and without keep-alive a vanished peer shows only on a write.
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
            self.conns
                .spawn(async move { connection(stream, peer, &builder, proxy, &stop).await });
        }
    }
}

/// A peer its listener doesn't trust, such as another project's container, is closed on unanswered:
/// it must not reach a service by its Host, past Cloudflare and with headers of its own making.
async fn connection<IO>(
    io: IO,
    peer: SocketAddr,
    builder: &http1::Builder,
    proxy: Arc<Proxy>,
    stop: &CancellationToken,
) where
    IO: AsyncRead + AsyncWrite + Unpin + Send + 'static,
{
    if !proxy.trusts(peer).await {
        tracing::debug!(%peer, "closed a connection from a peer this listener doesn't serve");
        return;
    }
    if let Err(err) = serve(io, builder, proxy, peer, stop).await {
        tracing::debug!(%peer, error = %err, "connection ended with an error");
    }
}

async fn serve<IO>(
    io: IO,
    builder: &http1::Builder,
    proxy: Arc<Proxy>,
    peer: SocketAddr,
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

#[cfg(test)]
mod tests {
    use tokio::io::{AsyncReadExt as _, AsyncWriteExt as _};

    use super::*;
    use crate::stdout::Stdout;

    const PEER: IpAddr = IpAddr::V4(Ipv4Addr::new(10, 0, 4, 254));

    fn peer_proxy(peers: Vec<IpAddr>) -> Arc<Proxy> {
        Arc::new(Proxy::new(
            Arc::new(Table::new()),
            Arc::new(Region::new(None)),
            upstream_client(Arc::new(Semaphore::new(1))),
            AccessLog::new(Stdout::start().unwrap()),
            Trust::Peers(Arc::new(TrustedPeers::new(peers))),
        ))
    }

    /// What a client at `from` reads back for one request.
    async fn answer(proxy: Arc<Proxy>, from: IpAddr) -> String {
        let (mut client, accepted) = tokio::io::duplex(4096);
        let served = tokio::spawn(async move {
            let stop = CancellationToken::new();
            let addr = SocketAddr::new(from, 40000);
            connection(accepted, addr, &server_builder(), proxy, &stop).await;
        });
        // A connection the proxy closed at once may refuse the write.
        let _ = client
            .write_all(b"GET / HTTP/1.1\r\nHost: app.example\r\nConnection: close\r\n\r\n")
            .await;
        let mut read = Vec::new();
        client.read_to_end(&mut read).await.unwrap();
        served.await.unwrap();
        String::from_utf8(read).unwrap()
    }

    #[tokio::test]
    async fn a_peer_the_listener_trusts_is_answered() {
        let answered = answer(peer_proxy(vec![PEER]), PEER).await;
        assert!(answered.starts_with("HTTP/1.1 404"), "{answered}");
    }

    /// Another project's container, say: it gets no HTTP at all, so it can't reach a service by its Host.
    #[tokio::test]
    async fn a_peer_the_listener_does_not_trust_is_closed_unanswered() {
        let stranger = IpAddr::V4(Ipv4Addr::new(10, 0, 4, 7));
        assert_eq!(answer(peer_proxy(vec![PEER]), stranger).await, "");
    }
}
