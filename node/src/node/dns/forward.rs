//! Passing a query to the host's resolvers and taking back their answer,
//! as it is. Each query gets its own socket, on a port the kernel picks,
//! and only an answer from the resolver asked, to the query sent, is taken.

use std::io;
use std::net::{Ipv4Addr, Ipv6Addr, SocketAddr};
use std::time::Duration;

use tokio::io::{AsyncReadExt as _, AsyncWriteExt as _};
use tokio::net::{TcpStream, UdpSocket};

/// How long one of the host's resolvers has to answer before the next is
/// asked.
const UPSTREAM_TIMEOUT: Duration = Duration::from_secs(2);
/// The largest DNS message, over either transport.
pub(super) const MAX_MESSAGE: usize = u16::MAX as usize;
/// A DNS header's size: the id, the flags and the four counts.
const HEADER: usize = 12;

/// The answer of the first of `upstreams` that answers `query` over UDP;
/// none when none does in time.
pub(super) async fn udp(query: &[u8], upstreams: &[SocketAddr]) -> Option<Vec<u8>> {
    for &upstream in upstreams {
        if let Ok(Ok(answer)) =
            tokio::time::timeout(UPSTREAM_TIMEOUT, udp_once(query, upstream)).await
        {
            return Some(answer);
        }
    }
    None
}

/// The answer of the first of `upstreams` that answers `query` over TCP;
/// none when none does in time.
pub(super) async fn tcp(query: &[u8], upstreams: &[SocketAddr]) -> Option<Vec<u8>> {
    for &upstream in upstreams {
        if let Ok(Ok(answer)) =
            tokio::time::timeout(UPSTREAM_TIMEOUT, tcp_once(query, upstream)).await
        {
            return Some(answer);
        }
    }
    None
}

/// Asks `upstream` over UDP, waiting for the answer to `query`: anything
/// else that arrives is dropped.
async fn udp_once(query: &[u8], upstream: SocketAddr) -> io::Result<Vec<u8>> {
    let local: SocketAddr = if upstream.is_ipv4() {
        (Ipv4Addr::UNSPECIFIED, 0).into()
    } else {
        (Ipv6Addr::UNSPECIFIED, 0).into()
    };
    let socket = UdpSocket::bind(local).await?;
    socket.connect(upstream).await?;
    socket.send(query).await?;
    let mut buf = vec![0; MAX_MESSAGE];
    loop {
        let len = socket.recv(&mut buf).await?;
        let answer = buf.get(..len).unwrap_or_default();
        if answers(query, answer) {
            return Ok(answer.to_vec());
        }
    }
}

/// Asks `upstream` over TCP, one query on its own connection.
async fn tcp_once(query: &[u8], upstream: SocketAddr) -> io::Result<Vec<u8>> {
    let mut stream = TcpStream::connect(upstream).await?;
    write_message(&mut stream, query).await?;
    let answer = read_message(&mut stream).await?;
    if answers(query, &answer) {
        Ok(answer)
    } else {
        Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "not the answer to the query",
        ))
    }
}

/// Whether `answer` is a response with `query`'s id.
fn answers(query: &[u8], answer: &[u8]) -> bool {
    answer.len() >= HEADER
        && query.get(..2) == answer.get(..2)
        && answer.get(2).is_some_and(|flags| flags & 0x80 != 0)
}

/// Reads one DNS message off a TCP stream: its two-byte length, then it.
pub(super) async fn read_message(stream: &mut TcpStream) -> io::Result<Vec<u8>> {
    let len = usize::from(stream.read_u16().await?);
    if len < HEADER {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "shorter than a DNS header",
        ));
    }
    let mut message = vec![0; len];
    stream.read_exact(&mut message).await?;
    Ok(message)
}

/// Writes one DNS message to a TCP stream, after its two-byte length.
pub(super) async fn write_message(stream: &mut TcpStream, message: &[u8]) -> io::Result<()> {
    let len = u16::try_from(message.len())
        .map_err(|_| io::Error::new(io::ErrorKind::InvalidInput, "longer than a DNS message"))?;
    let mut framed = Vec::with_capacity(message.len() + 2);
    framed.extend_from_slice(&len.to_be_bytes());
    framed.extend_from_slice(message);
    stream.write_all(&framed).await
}
