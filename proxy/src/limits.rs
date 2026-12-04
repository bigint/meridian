//! File descriptors: how many the proxy may hold, and how it shares them.
//!
//! Every client connection holds one, and so does every connection to a
//! backend, pooled or upgraded. Past the soft `RLIMIT_NOFILE` every accept
//! and every connect fails, and every service on the node answers 502. So
//! the soft limit goes up to the hard one, and what is left once
//! [`RESERVE`] is set aside goes half to client connections, half to
//! backend connections: past its share a client waits in the listen
//! backlog, and a backend connection waits for another to close.

use std::io;
use std::pin::Pin;
use std::task::{Context, Poll};

use nix::errno::Errno;
use nix::sys::resource::{Resource, getrlimit, setrlimit};
use tokio::io::{AsyncRead, AsyncWrite, ReadBuf};
use tokio::sync::{OwnedSemaphorePermit, Semaphore};

use meridian_proto::runtime::report;

/// Kept for everything but proxied traffic: the listeners, the control
/// socket and its connections, the health checks, the state files, stdout
/// and the runtime's own. A few dozen in use at most; the rest is slack.
const RESERVE: u64 = 256;
/// The fewest client or backend connections allowed, however low the
/// limit: below this the proxy would be no use to anyone.
const MIN_CONNECTIONS: usize = 64;
/// The highest soft limit asked for: Linux's default `nr_open`, the most a
/// process may have open there. A hard limit of unlimited can't be a soft
/// limit, and nothing here needs more.
const MAX_NOFILE: u64 = 1 << 20;
/// The usual soft limit, assumed when it can't be read.
const DEFAULT_NOFILE: u64 = 1024;

/// How many connections each side may hold.
#[derive(Debug, Clone, Copy)]
pub struct Budget {
    /// Client connections, across every listener.
    pub clients: usize,
    /// Connections to backends and to other nodes' proxies.
    pub backends: usize,
}

impl Budget {
    /// Raises the soft `RLIMIT_NOFILE` to the hard limit, logging the
    /// outcome once, and splits what it allows. Never fails: a limit that
    /// can't be raised is used as it is.
    pub fn raise() -> Self {
        Self::of(raise_nofile())
    }

    fn of(nofile: u64) -> Self {
        let spare = usize::try_from(nofile.saturating_sub(RESERVE)).unwrap_or(usize::MAX);
        let half = (spare / 2).clamp(MIN_CONNECTIONS, Semaphore::MAX_PERMITS);
        Self {
            clients: half,
            backends: half,
        }
    }
}

/// The soft limit in force once raised as far as it may go.
fn raise_nofile() -> u64 {
    let (soft, hard) = match getrlimit(Resource::RLIMIT_NOFILE) {
        Ok(limits) => limits,
        Err(err) => {
            tracing::warn!(error = %report(&err), nofile = DEFAULT_NOFILE, "read the file descriptor limit");
            return DEFAULT_NOFILE;
        }
    };
    let wanted = hard.min(MAX_NOFILE);
    if soft >= wanted {
        tracing::info!(nofile = soft, "file descriptor limit");
        return soft;
    }
    match setrlimit(Resource::RLIMIT_NOFILE, wanted, hard) {
        Ok(()) => {
            tracing::info!(
                nofile = wanted,
                was = soft,
                "raised the file descriptor limit"
            );
            wanted
        }
        Err(err) => {
            tracing::warn!(
                error = %report(&err),
                nofile = soft,
                hard,
                "could not raise the file descriptor limit",
            );
            soft
        }
    }
}

/// Whether a failed accept or connect means the process or the system is
/// out of file descriptors, or of the memory for another socket.
pub fn out_of_fds(err: &io::Error) -> bool {
    matches!(
        err.raw_os_error().map(Errno::from_raw),
        Some(Errno::EMFILE | Errno::ENFILE | Errno::ENOBUFS | Errno::ENOMEM)
    )
}

/// A client connection and its slot, given back when it closes: after its
/// WebSocket closes, for one that upgraded.
pub struct Slotted<IO> {
    io: IO,
    _slot: OwnedSemaphorePermit,
}

impl<IO> Slotted<IO> {
    pub fn new(io: IO, slot: OwnedSemaphorePermit) -> Self {
        Self { io, _slot: slot }
    }
}

impl<IO: AsyncRead + Unpin> AsyncRead for Slotted<IO> {
    fn poll_read(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        buf: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        Pin::new(&mut self.io).poll_read(cx, buf)
    }
}

impl<IO: AsyncWrite + Unpin> AsyncWrite for Slotted<IO> {
    fn poll_write(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        buf: &[u8],
    ) -> Poll<io::Result<usize>> {
        Pin::new(&mut self.io).poll_write(cx, buf)
    }

    fn poll_write_vectored(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        bufs: &[io::IoSlice<'_>],
    ) -> Poll<io::Result<usize>> {
        Pin::new(&mut self.io).poll_write_vectored(cx, bufs)
    }

    fn is_write_vectored(&self) -> bool {
        self.io.is_write_vectored()
    }

    fn poll_flush(mut self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<io::Result<()>> {
        Pin::new(&mut self.io).poll_flush(cx)
    }

    fn poll_shutdown(mut self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<io::Result<()>> {
        Pin::new(&mut self.io).poll_shutdown(cx)
    }
}
