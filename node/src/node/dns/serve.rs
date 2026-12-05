//! The resolver's listeners: one UDP socket and one TCP listener on the
//! gateway, each answering only this node's containers, with a bound on
//! how much they take on at once, in all and from any one container, so
//! one container can't starve the others.

use std::collections::HashMap;
use std::net::{IpAddr, SocketAddr};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use tokio::net::{TcpListener, TcpStream, UdpSocket};
use tokio::sync::{Semaphore, watch};
use tokio_util::sync::CancellationToken;

use super::answer::{self, Reply, Transport};
use super::forward::{self, MAX_MESSAGE};
use super::{Subnet, Table};

/// The most UDP queries waiting on the host's resolvers at once; more are
/// answered with a failure, and their clients ask again.
const MAX_FORWARDS: usize = 128;
/// The most of those from one client.
const MAX_CLIENT_FORWARDS: usize = 32;
/// The most TCP clients at once; more are turned away.
const MAX_CONNECTIONS: usize = 64;
/// The most of those from one client address.
const MAX_CLIENT_CONNECTIONS: usize = 8;
/// How long a TCP client may take to send its next query, or to take an
/// answer, before it is dropped.
const IDLE_TIMEOUT: Duration = Duration::from_secs(10);
/// How long a listener waits after an error before taking the next client,
/// so one that keeps failing doesn't spin.
const ERROR_PAUSE: Duration = Duration::from_millis(50);

/// Answers UDP queries on `socket` from `clients` until `stop`.
pub(super) async fn udp(
    socket: Arc<UdpSocket>,
    clients: Subnet,
    table: watch::Receiver<Arc<Table>>,
    stop: CancellationToken,
) {
    let permits = Arc::new(Semaphore::new(MAX_FORWARDS));
    let client_forwards = PerClient::new(MAX_CLIENT_FORWARDS);
    let mut buf = vec![0; MAX_MESSAGE];
    loop {
        let received = tokio::select! {
            () = stop.cancelled() => return,
            received = socket.recv_from(&mut buf) => received,
        };
        let (len, peer) = match received {
            Ok(received) => received,
            Err(err) => {
                tracing::debug!("private DNS: receive: {err}");
                pause(&stop).await;
                continue;
            }
        };
        if !clients.contains(peer.ip()) {
            continue;
        }
        let query = buf.get(..len).unwrap_or_default();
        let current = Arc::clone(&table.borrow());
        match answer::reply(query, &current, peer.ip(), Transport::Udp) {
            Reply::Answer(answer) => send(&socket, &answer, peer).await,
            Reply::Ignore => {}
            Reply::Forward => {
                let taken = client_forwards
                    .take(peer.ip())
                    .zip(Arc::clone(&permits).try_acquire_owned().ok());
                let Some(taken) = taken else {
                    if let Some(failed) = answer::servfail(query) {
                        send(&socket, &failed, peer).await;
                    }
                    continue;
                };
                let query = query.to_vec();
                let socket = Arc::clone(&socket);
                let stop = stop.clone();
                tokio::spawn(async move {
                    let _taken = taken;
                    let forwarded = stop
                        .run_until_cancelled(forward::udp(&query, &current.upstreams))
                        .await;
                    let answer = match forwarded {
                        // Stopping: no answer at all.
                        None => return,
                        Some(Some(answer)) => answer,
                        Some(None) => match answer::servfail(&query) {
                            Some(failed) => failed,
                            None => return,
                        },
                    };
                    send(&socket, &answer, peer).await;
                });
            }
        }
    }
}

/// Sends `answer` to `peer`; a failure is only logged.
async fn send(socket: &UdpSocket, answer: &[u8], peer: SocketAddr) {
    if let Err(err) = socket.send_to(answer, peer).await {
        tracing::debug!("private DNS: answer {peer}: {err}");
    }
}

/// Answers TCP clients on `listener` from `clients` until `stop`.
pub(super) async fn tcp(
    listener: TcpListener,
    clients: Subnet,
    table: watch::Receiver<Arc<Table>>,
    stop: CancellationToken,
) {
    let permits = Arc::new(Semaphore::new(MAX_CONNECTIONS));
    let client_connections = PerClient::new(MAX_CLIENT_CONNECTIONS);
    loop {
        let accepted = tokio::select! {
            () = stop.cancelled() => return,
            accepted = listener.accept() => accepted,
        };
        let (stream, peer) = match accepted {
            Ok(accepted) => accepted,
            Err(err) => {
                tracing::debug!("private DNS: accept: {err}");
                pause(&stop).await;
                continue;
            }
        };
        if !clients.contains(peer.ip()) {
            continue;
        }
        let taken = client_connections
            .take(peer.ip())
            .zip(Arc::clone(&permits).try_acquire_owned().ok());
        let Some(taken) = taken else {
            continue;
        };
        let table = table.clone();
        let stop = stop.clone();
        tokio::spawn(async move {
            let _taken = taken;
            stop.run_until_cancelled(connection(stream, peer.ip(), table))
                .await;
        });
    }
}

/// Answers one TCP client's queries, one after another, until it closes,
/// sends something that isn't a query, or goes idle.
async fn connection(mut stream: TcpStream, client: IpAddr, table: watch::Receiver<Arc<Table>>) {
    loop {
        let Ok(Ok(query)) =
            tokio::time::timeout(IDLE_TIMEOUT, forward::read_message(&mut stream)).await
        else {
            return;
        };
        let current = Arc::clone(&table.borrow());
        let answer = match answer::reply(&query, &current, client, Transport::Tcp) {
            Reply::Answer(answer) => answer,
            Reply::Forward => match forward::tcp(&query, &current.upstreams).await {
                Some(answer) => answer,
                None => match answer::servfail(&query) {
                    Some(failed) => failed,
                    None => return,
                },
            },
            Reply::Ignore => return,
        };
        let written =
            tokio::time::timeout(IDLE_TIMEOUT, forward::write_message(&mut stream, &answer)).await;
        if !matches!(written, Ok(Ok(()))) {
            return;
        }
    }
}

/// Waits [`ERROR_PAUSE`], or until `stop`.
async fn pause(stop: &CancellationToken) {
    stop.run_until_cancelled(tokio::time::sleep(ERROR_PAUSE))
        .await;
}

/// How many of something each client address has going at once.
#[derive(Debug)]
struct PerClient {
    counts: Arc<Mutex<HashMap<IpAddr, usize>>>,
    max: usize,
}

impl PerClient {
    fn new(max: usize) -> Self {
        Self {
            counts: Arc::default(),
            max,
        }
    }

    /// One more for `client`, given back when the slot drops; none when it
    /// has the most already.
    fn take(&self, client: IpAddr) -> Option<Slot> {
        let mut counts = self.counts.lock().unwrap_or_else(PoisonError::into_inner);
        let count = counts.entry(client).or_default();
        if *count >= self.max {
            return None;
        }
        *count += 1;
        Some(Slot {
            counts: Arc::clone(&self.counts),
            client,
        })
    }
}

/// One client's share of a [`PerClient`], held while its query or
/// connection lasts.
#[derive(Debug)]
struct Slot {
    counts: Arc<Mutex<HashMap<IpAddr, usize>>>,
    client: IpAddr,
}

impl Drop for Slot {
    fn drop(&mut self) {
        let mut counts = self.counts.lock().unwrap_or_else(PoisonError::into_inner);
        if let Some(count) = counts.get_mut(&self.client) {
            *count = count.saturating_sub(1);
            if *count == 0 {
                counts.remove(&self.client);
            }
        }
    }
}
