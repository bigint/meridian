use std::io;
use std::net::{IpAddr, Ipv4Addr, SocketAddr};
use std::os::unix::fs::MetadataExt as _;
use std::sync::Arc;
use std::time::Duration;

use meridian_proto::runtime::report;
use socket2::{Domain, Socket, Type};
use tokio::net::{TcpListener, UdpSocket};
use tokio::sync::watch;
use tokio_util::sync::{CancellationToken, DropGuard};

use super::{INSTANCE_ENV, PORT, Subnet, TABLE, Table, Wanted, ready_path, serve, table_path};

const POLL: Duration = Duration::from_millis(250);
const UPSTREAMS_EVERY: Duration = Duration::from_secs(5);
// The resolver runs on the host's network, so these are the host's own.
const RESOLV_CONF: &str = "/etc/resolv.conf";
const FALLBACK_UPSTREAM: IpAddr = IpAddr::V4(Ipv4Addr::new(1, 1, 1, 1));
// As the C library does.
const MAX_UPSTREAMS: usize = 3;
// As tokio's own `bind` has it.
const BACKLOG: i32 = 1024;

#[derive(Debug)]
struct Listening {
    gateway: Ipv4Addr,
    clients: Subnet,
    _stop: DropGuard,
}

pub async fn run(shutdown: CancellationToken) {
    let ready = std::env::var(INSTANCE_ENV)
        .ok()
        .filter(|instance| !instance.is_empty())
        .map(|instance| ready_path(&instance));
    let table = watch::Sender::new(Arc::<Table>::default());
    let mut listening: Option<Listening> = None;
    let mut wanted = Wanted::default();
    let mut seen = None;
    let mut upstreams = Vec::new();
    let mut upstreams_at: Option<tokio::time::Instant> = None;
    let mut failing: Option<String> = None;
    let mut marked = false;
    loop {
        reload(&mut wanted, &mut seen, &mut failing).await;
        relisten(&wanted, &mut listening, &table, &shutdown, &mut failing);

        if upstreams_at.is_none_or(|at| at.elapsed() >= UPSTREAMS_EVERY) {
            upstreams = read_upstreams(wanted.gateway).await;
            upstreams_at = Some(tokio::time::Instant::now());
        }
        publish(&table, &wanted, &upstreams);

        if !marked
            && listening.is_some()
            && let Some(ready) = &ready
        {
            match tokio::fs::write(ready, b"").await {
                Ok(()) => marked = true,
                Err(err) => warn_once(&mut failing, format!("mark ready: {err}")),
            }
        }

        if shutdown
            .run_until_cancelled(tokio::time::sleep(POLL))
            .await
            .is_none()
        {
            return;
        }
    }
}

async fn reload(
    wanted: &mut Wanted,
    seen: &mut Option<(u64, u64, i64, i64)>,
    failing: &mut Option<String>,
) {
    let id = file_id().await;
    if id.is_some() && id != *seen {
        match load().await {
            Ok(loaded) => {
                *wanted = loaded;
                *seen = id;
            }
            Err(err) => warn_once(failing, format!("read {TABLE}: {}", report(&err))),
        }
    }
}

fn relisten(
    wanted: &Wanted,
    listening: &mut Option<Listening>,
    table: &watch::Sender<Arc<Table>>,
    shutdown: &CancellationToken,
    failing: &mut Option<String>,
) {
    let place = wanted
        .gateway
        .zip(wanted.subnet.as_deref().and_then(Subnet::parse));
    let here = listening
        .as_ref()
        .map(|listening| (listening.gateway, listening.clients));
    if place != here {
        // The old address goes first: the new one may be the same.
        *listening = None;
        if let Some((gateway, clients)) = place {
            match listen(gateway, clients, table, shutdown) {
                Ok(listens) => {
                    *listening = Some(listens);
                    *failing = None;
                    tracing::info!("private DNS on {gateway}:{PORT}");
                }
                Err(err) => warn_once(failing, report(&err)),
            }
        }
    }
}

fn publish(table: &watch::Sender<Arc<Table>>, wanted: &Wanted, upstreams: &[SocketAddr]) {
    let next = Table {
        names: wanted.names.clone(),
        callers: wanted.callers.clone(),
        upstreams: upstreams.to_vec(),
    };
    table.send_if_modified(|current| {
        if **current == next {
            return false;
        }
        *current = Arc::new(next);
        true
    });
}

fn warn_once(failing: &mut Option<String>, error: String) {
    if failing.as_ref() != Some(&error) {
        tracing::warn!("private DNS: {error}");
        *failing = Some(error);
    }
}

// meridian-node writes a new file and renames it over, so these tell versions apart.
async fn file_id() -> Option<(u64, u64, i64, i64)> {
    let meta = tokio::fs::metadata(table_path()).await.ok()?;
    Some((meta.dev(), meta.ino(), meta.mtime(), meta.mtime_nsec()))
}

async fn load() -> io::Result<Wanted> {
    let data = tokio::fs::read(table_path()).await?;
    serde_json::from_slice(&data).map_err(io::Error::other)
}

fn listen(
    gateway: Ipv4Addr,
    clients: Subnet,
    table: &watch::Sender<Arc<Table>>,
    shutdown: &CancellationToken,
) -> Result<Listening, BindError> {
    let addr = SocketAddr::from((gateway, PORT));
    let udp = bind(addr, Type::DGRAM)
        .and_then(|socket| UdpSocket::from_std(socket.into()))
        .map_err(|source| BindError {
            transport: "udp",
            addr,
            source,
        })?;
    let tcp = bind(addr, Type::STREAM)
        .and_then(|socket| {
            socket.listen(BACKLOG)?;
            TcpListener::from_std(socket.into())
        })
        .map_err(|source| BindError {
            transport: "tcp",
            addr,
            source,
        })?;
    let stop = shutdown.child_token();
    tokio::spawn(serve::udp(
        Arc::new(udp),
        clients,
        table.subscribe(),
        stop.clone(),
    ));
    tokio::spawn(serve::tcp(tcp, clients, table.subscribe(), stop.clone()));
    Ok(Listening {
        gateway,
        clients,
        _stop: stop.drop_guard(),
    })
}

fn bind(addr: SocketAddr, kind: Type) -> io::Result<Socket> {
    let socket = Socket::new(Domain::IPV4, kind, None)?;
    socket.set_reuse_address(true)?;
    socket.set_reuse_port(true)?;
    socket.set_nonblocking(true)?;
    socket.bind(&addr.into())?;
    Ok(socket)
}

#[derive(Debug, thiserror::Error)]
#[error("listen on {transport} {addr}")]
struct BindError {
    transport: &'static str,
    addr: SocketAddr,
    #[source]
    source: io::Error,
}

async fn read_upstreams(gateway: Option<Ipv4Addr>) -> Vec<SocketAddr> {
    let conf = tokio::fs::read_to_string(RESOLV_CONF)
        .await
        .unwrap_or_default();
    let mut found: Vec<SocketAddr> = conf
        .lines()
        .filter_map(|line| {
            let mut words = line.split_whitespace();
            (words.next() == Some("nameserver")).then(|| words.next())?
        })
        // A scoped IPv6 address, `fe80::1%eth0`, doesn't parse: skipped.
        .filter_map(|addr| addr.parse::<IpAddr>().ok())
        .filter(|addr| gateway.is_none_or(|gateway| *addr != IpAddr::V4(gateway)))
        .map(|addr| SocketAddr::new(addr, PORT))
        .take(MAX_UPSTREAMS)
        .collect();
    if found.is_empty() {
        found.push(SocketAddr::new(FALLBACK_UPSTREAM, PORT));
    }
    found
}
