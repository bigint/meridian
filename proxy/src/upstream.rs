use std::error::Error as StdError;
use std::pin::Pin;
use std::sync::{Arc, Mutex, PoisonError};
use std::task::{Context, Poll};

use bytes::Bytes;
use hyper::body::{Body, Frame, SizeHint};

type BoxError = Box<dyn StdError + Send + Sync>;

/// Until the backend first asks, the body can be taken back and sent to another address.
pub struct Lent<B> {
    kept: Kept<B>,
    body: Option<B>,
}

pub struct Kept<B>(Arc<Mutex<Option<B>>>);

impl<B> Lent<B> {
    pub fn new(body: B) -> Self {
        Self {
            kept: Kept(Arc::new(Mutex::new(Some(body)))),
            body: None,
        }
    }

    pub fn kept(&self) -> Kept<B> {
        Kept(Arc::clone(&self.kept.0))
    }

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

#[derive(Debug, thiserror::Error)]
#[error("the request body went to another address")]
struct TakenBack;
