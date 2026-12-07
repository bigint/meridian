//! Past the soft `RLIMIT_NOFILE` every accept and connect fails, so raise it and split it.

use std::io;
use std::pin::Pin;
use std::task::{Context, Poll};

use nix::errno::Errno;
use nix::sys::resource::{Resource, getrlimit, setrlimit};
use tokio::io::{AsyncRead, AsyncWrite, ReadBuf};
use tokio::sync::{OwnedSemaphorePermit, Semaphore};

use meridian_proto::runtime::report;

/// For listeners, control socket, health checks, state files and stdout; a few dozen used at most.
const RESERVE: u64 = 256;
/// Below this the proxy would be no use to anyone.
const MIN_CONNECTIONS: usize = 64;
/// Linux's default `nr_open`; an unlimited hard limit can't be a soft one.
const MAX_NOFILE: u64 = 1 << 20;
/// Assumed when the limit can't be read.
const DEFAULT_NOFILE: u64 = 1024;

#[derive(Debug, Clone, Copy)]
pub struct Budget {
    pub clients: usize,
    pub backends: usize,
}

impl Budget {
    /// Never fails: a limit that can't be raised is used as it is.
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

pub fn out_of_fds(err: &io::Error) -> bool {
    matches!(
        err.raw_os_error().map(Errno::from_raw),
        Some(Errno::EMFILE | Errno::ENFILE | Errno::ENOBUFS | Errno::ENOMEM)
    )
}

/// The slot goes back after the WebSocket closes, for one that upgraded.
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
