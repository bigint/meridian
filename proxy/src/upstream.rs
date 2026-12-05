//! What bounds a request to a backend: a cap on the connections open to
//! backends, and a deadline on a request body that stops arriving; and a
//! request body that can be taken back while its backend hasn't asked for
//! it.

use std::error::Error as StdError;
use std::fmt;
use std::future::Future;
use std::io;
use std::pin::Pin;
use std::sync::{Arc, Mutex, PoisonError};
use std::task::{Context, Poll};
use std::time::Duration;

use bytes::Bytes;
use http::Uri;
use hyper::body::{Body, Frame, SizeHint};
use hyper::rt::{Read, ReadBufCursor, Write};
use hyper_util::client::legacy::connect::{Connected, Connection};
use tokio::sync::{OwnedSemaphorePermit, Semaphore};
use tokio::time::{Instant, Sleep, sleep};
use tower::Service;

type BoxError = Box<dyn StdError + Send + Sync>;

/// A connector whose connections each hold a permit from a shared
/// [`Semaphore`] for as long as they stay open, pooled or upgraded. With
/// none free, a connect waits up to `wait` for one, then fails.
#[derive(Debug, Clone)]
pub struct Capped<C> {
    inner: C,
    permits: Arc<Semaphore>,
    wait: Duration,
}

impl<C> Capped<C> {
    pub fn new(inner: C, permits: Arc<Semaphore>, wait: Duration) -> Self {
        Self {
            inner,
            permits,
            wait,
        }
    }
}

impl<C> Service<Uri> for Capped<C>
where
    C: Service<Uri> + Clone + Send + 'static,
    C::Response: Send,
    C::Error: Into<BoxError>,
    C::Future: Send,
{
    type Response = Held<C::Response>;
    type Error = BoxError;
    type Future = Pin<Box<dyn Future<Output = Result<Self::Response, BoxError>> + Send>>;

    fn poll_ready(&mut self, cx: &mut Context<'_>) -> Poll<Result<(), BoxError>> {
        self.inner.poll_ready(cx).map_err(Into::into)
    }

    fn call(&mut self, uri: Uri) -> Self::Future {
        // The readied connector makes this call; a fresh clone stays.
        let clone = self.inner.clone();
        let mut inner = std::mem::replace(&mut self.inner, clone);
        let permits = Arc::clone(&self.permits);
        let wait = self.wait;
        Box::pin(async move {
            let permit = tokio::time::timeout(wait, permits.acquire_owned())
                .await
                .map_err(|_| Saturated)??;
            let io = inner.call(uri).await.map_err(Into::into)?;
            Ok(Held {
                io,
                _permit: permit,
            })
        })
    }
}

/// A connect that found every capped backend connection in use for as long
/// as it could wait: it says nothing of the backend it was for.
#[derive(Debug, thiserror::Error)]
#[error("too many backend connections open")]
pub struct Saturated;

/// A backend connection and its permit, given back when it closes.
#[derive(Debug)]
pub struct Held<IO> {
    io: IO,
    _permit: OwnedSemaphorePermit,
}

impl<IO: Read + Unpin> Read for Held<IO> {
    fn poll_read(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        buf: ReadBufCursor<'_>,
    ) -> Poll<io::Result<()>> {
        Pin::new(&mut self.io).poll_read(cx, buf)
    }
}

impl<IO: Write + Unpin> Write for Held<IO> {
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

impl<IO: Connection> Connection for Held<IO> {
    fn connected(&self) -> Connected {
        self.io.connected()
    }
}

/// When a request last moved towards its backend, and whether its client
/// stalled: shared by its body and the wait for its response.
#[derive(Debug, Clone)]
pub struct Progress(Arc<Mutex<Moved>>);

#[derive(Debug, Clone, Copy)]
struct Moved {
    at: Instant,
    stalled: bool,
}

impl Progress {
    pub fn start() -> Self {
        Self(Arc::new(Mutex::new(Moved {
            at: Instant::now(),
            stalled: false,
        })))
    }

    /// When the backend last took part of the request: its start, or the
    /// last of its body.
    pub fn at(&self) -> Instant {
        self.get().at
    }

    /// Whether the client stopped sending the body partway.
    pub fn stalled(&self) -> bool {
        self.get().stalled
    }

    fn get(&self) -> Moved {
        *self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    fn update(&self, update: impl FnOnce(&mut Moved)) {
        update(&mut self.0.lock().unwrap_or_else(PoisonError::into_inner));
    }
}

/// A request body that fails once its client has had nothing to send for
/// `timeout` while the backend waited for more. Time the backend spends
/// not reading doesn't count: the clock runs only while it asks.
pub struct StallBody<B> {
    body: B,
    timeout: Duration,
    deadline: Option<Pin<Box<Sleep>>>,
    progress: Progress,
}

impl<B> StallBody<B> {
    pub fn new(body: B, timeout: Duration, progress: Progress) -> Self {
        Self {
            body,
            timeout,
            deadline: None,
            progress,
        }
    }
}

impl<B> Body for StallBody<B>
where
    B: Body<Data = Bytes> + Unpin,
    B::Error: Into<BoxError>,
{
    type Data = Bytes;
    type Error = BoxError;

    fn poll_frame(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
    ) -> Poll<Option<Result<Frame<Bytes>, BoxError>>> {
        let this = &mut *self;
        match Pin::new(&mut this.body).poll_frame(cx) {
            Poll::Ready(frame) => {
                this.deadline = None;
                this.progress.update(|moved| moved.at = Instant::now());
                Poll::Ready(frame.map(|frame| frame.map_err(Into::into)))
            }
            Poll::Pending => {
                let timeout = this.timeout;
                let deadline = this
                    .deadline
                    .get_or_insert_with(|| Box::pin(sleep(timeout)));
                if deadline.as_mut().poll(cx).is_pending() {
                    return Poll::Pending;
                }
                this.progress.update(|moved| moved.stalled = true);
                Poll::Ready(Some(Err(Box::new(Stalled(timeout)))))
            }
        }
    }

    fn is_end_stream(&self) -> bool {
        self.body.is_end_stream()
    }

    fn size_hint(&self) -> SizeHint {
        self.body.size_hint()
    }
}

/// A request body that stays the proxy's until its backend first asks for
/// any of it. A request whose connect failed never did, so its body, however
/// long and whether or not its length is known, can be taken back with
/// [`Kept::take`] and sent to another address.
pub struct Lent<B> {
    kept: Kept<B>,
    /// The body, once the backend has asked for it.
    body: Option<B>,
}

/// The way back to a [`Lent`] body.
pub struct Kept<B>(Arc<Mutex<Option<B>>>);

impl<B> Lent<B> {
    pub fn new(body: B) -> Self {
        Self {
            kept: Kept(Arc::new(Mutex::new(Some(body)))),
            body: None,
        }
    }

    /// The way to take the body back while the backend hasn't asked for it.
    pub fn kept(&self) -> Kept<B> {
        Kept(Arc::clone(&self.kept.0))
    }

    /// `look` at the body, wherever it is; `None` once taken back.
    fn look<T>(&self, look: impl FnOnce(&B) -> T) -> Option<T> {
        match &self.body {
            Some(body) => Some(look(body)),
            None => self
                .kept
                .0
                .lock()
                .unwrap_or_else(PoisonError::into_inner)
                .as_ref()
                .map(look),
        }
    }
}

impl<B> Kept<B> {
    /// The body, unless its backend has asked for some of it.
    pub fn take(&self) -> Option<B> {
        self.0.lock().unwrap_or_else(PoisonError::into_inner).take()
    }
}

impl<B> Body for Lent<B>
where
    B: Body<Data = Bytes> + Unpin,
    B::Error: Into<BoxError>,
{
    type Data = Bytes;
    type Error = BoxError;

    fn poll_frame(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
    ) -> Poll<Option<Result<Frame<Bytes>, BoxError>>> {
        let this = &mut *self;
        if this.body.is_none() {
            this.body = this.kept.take();
        }
        let Some(body) = &mut this.body else {
            return Poll::Ready(Some(Err(Box::new(TakenBack))));
        };
        Pin::new(body)
            .poll_frame(cx)
            .map(|frame| frame.map(|frame| frame.map_err(Into::into)))
    }

    fn is_end_stream(&self) -> bool {
        self.look(B::is_end_stream).unwrap_or(false)
    }

    fn size_hint(&self) -> SizeHint {
        self.look(B::size_hint).unwrap_or_default()
    }
}

/// A [`Lent`] body asked for after it was taken back.
#[derive(Debug, thiserror::Error)]
#[error("the request body went to another address")]
struct TakenBack;

/// A request body that stopped arriving.
#[derive(Debug)]
struct Stalled(Duration);

impl fmt::Display for Stalled {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "the request body sent nothing for {:?}", self.0)
    }
}

impl StdError for Stalled {}
