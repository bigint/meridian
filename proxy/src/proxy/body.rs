use std::pin::Pin;
use std::task::{Context, Poll, ready};
use std::time::Instant;

use bytes::Bytes;
use http::header::{CONTENT_TYPE, HeaderMap, HeaderName, HeaderValue};
use http::{Response, StatusCode};
use hyper::body::{Body, Frame, Incoming, SizeHint};
use hyper::upgrade::OnUpgrade;
use hyper_util::rt::TokioIo;
use meridian_proto::access::AccessLine;

use super::headers::remove_hop_by_hop;
use crate::access_log::{self, AccessLog};
use crate::table::Lease;
use crate::trace::X_MERIDIAN_TRACE;
use meridian_proto::runtime::report;

/// nginx's status for a client gone before its response; only ever logged.
const CLIENT_CLOSED: u16 = 499;

/// Writing the line lets the target go.
pub(super) struct Pending {
    pub(super) log: AccessLog,
    pub(super) line: AccessLine,
    pub(super) start: Instant,
    pub(super) remote: bool,
    pub(super) lease: Option<Lease>,
    pub(super) trace: Option<HeaderValue>,
}

impl Pending {
    /// Another node's proxy's trace goes further, so it stands; an app's own never does.
    fn stamp(&self, headers: &mut HeaderMap) {
        if self.remote && headers.contains_key(X_MERIDIAN_TRACE) {
            return;
        }
        headers.remove(X_MERIDIAN_TRACE);
        if let Some(trace) = &self.trace {
            headers.insert(X_MERIDIAN_TRACE, trace.clone());
        }
    }

    fn write(mut self, status: u16, bytes: u64) {
        self.line.time = access_log::now();
        self.line.status = status;
        self.line.duration = u64::try_from(self.start.elapsed().as_nanos()).unwrap_or(u64::MAX);
        self.line.resp_content_length = bytes;
        self.log.write(&self.line);
        drop(self.lease);
    }
}

/// Dropped while still holding it means the client went away first: 499.
pub(super) struct Guard(pub(super) Option<Pending>);

impl Guard {
    pub(super) fn retarget(&mut self, target: &str, service: &str, lease: Option<Lease>) {
        if let Some(pending) = &mut self.0 {
            target.clone_into(&mut pending.line.target);
            service.clone_into(&mut pending.line.service);
            pending.remote = lease.is_none();
            pending.lease = lease;
        }
    }

    pub(super) fn respond(mut self, response: Response<Incoming>) -> Response<ProxyBody> {
        let (mut parts, body) = response.into_parts();
        remove_hop_by_hop(&mut parts.headers);
        let pending = self.0.take();
        if let Some(pending) = &pending {
            pending.stamp(&mut parts.headers);
        }
        let body = ProxyBody {
            inner: Inner::Upstream(body),
            pending,
            status: parts.status.as_u16(),
            bytes: 0,
        };
        Response::from_parts(parts, body)
    }

    pub(super) fn respond_empty(mut self, status: StatusCode) -> Response<ProxyBody> {
        let pending = self.0.take();
        let mut headers = HeaderMap::new();
        if let Some(pending) = &pending {
            pending.stamp(&mut headers);
        }
        let body = ProxyBody {
            inner: Inner::Fixed(None),
            pending,
            status: status.as_u16(),
            bytes: 0,
        };
        let mut response = Response::new(body);
        *response.status_mut() = status;
        *response.headers_mut() = headers;
        response
    }

    /// The access line is written, with 101, once both sides close.
    pub(super) fn upgrade(
        mut self,
        mut response: Response<Incoming>,
        client: OnUpgrade,
    ) -> Response<ProxyBody> {
        let upstream = hyper::upgrade::on(&mut response);
        let pending = self.0.take();
        if let Some(pending) = &pending {
            pending.stamp(response.headers_mut());
        }
        tokio::spawn(async move {
            let sent = match tokio::try_join!(client, upstream) {
                Ok((client, upstream)) => {
                    let (mut client, mut upstream) = (TokioIo::new(client), TokioIo::new(upstream));
                    tokio::io::copy_bidirectional(&mut client, &mut upstream)
                        .await
                        .map_or(0, |(_, to_client)| to_client)
                }
                Err(err) => {
                    tracing::debug!(error = %report(&err), "upgrade failed");
                    0
                }
            };
            if let Some(pending) = pending {
                pending.write(StatusCode::SWITCHING_PROTOCOLS.as_u16(), sent);
            }
        });
        let (parts, _) = response.into_parts();
        Response::from_parts(parts, ProxyBody::empty())
    }
}

impl Drop for Guard {
    fn drop(&mut self) {
        if let Some(pending) = self.0.take() {
            pending.write(CLIENT_CLOSED, 0);
        }
    }
}

/// Dropped before the end means the client went away mid-response: 499.
pub struct ProxyBody {
    inner: Inner,
    pending: Option<Pending>,
    status: u16,
    bytes: u64,
}

enum Inner {
    Upstream(Incoming),
    Fixed(Option<Bytes>),
}

impl ProxyBody {
    fn empty() -> Self {
        Self::fixed(None)
    }

    fn fixed(bytes: Option<Bytes>) -> Self {
        Self {
            inner: Inner::Fixed(bytes),
            pending: None,
            status: 0,
            bytes: 0,
        }
    }

    fn finish(&mut self, status: u16) {
        if let Some(pending) = self.pending.take() {
            pending.write(status, self.bytes);
        }
    }
}

impl Body for ProxyBody {
    type Data = Bytes;
    type Error = hyper::Error;

    fn poll_frame(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
    ) -> Poll<Option<Result<Frame<Bytes>, hyper::Error>>> {
        let this = &mut *self;
        let frame = match &mut this.inner {
            Inner::Upstream(body) => ready!(Pin::new(body).poll_frame(cx)),
            Inner::Fixed(bytes) => bytes.take().map(|bytes| Ok(Frame::data(bytes))),
        };
        match &frame {
            Some(Ok(frame)) => {
                if let Some(data) = frame.data_ref() {
                    let len = u64::try_from(data.len()).unwrap_or(u64::MAX);
                    this.bytes = this.bytes.saturating_add(len);
                }
            }
            // The end, or the backend failed mid-body: either way the client's status stands.
            None | Some(Err(_)) => this.finish(this.status),
        }
        Poll::Ready(frame)
    }

    fn is_end_stream(&self) -> bool {
        match &self.inner {
            Inner::Upstream(body) => body.is_end_stream(),
            Inner::Fixed(bytes) => bytes.is_none(),
        }
    }

    fn size_hint(&self) -> SizeHint {
        match &self.inner {
            Inner::Upstream(body) => body.size_hint(),
            Inner::Fixed(bytes) => SizeHint::with_exact(
                bytes
                    .as_ref()
                    .map_or(0, |b| u64::try_from(b.len()).unwrap_or(u64::MAX)),
            ),
        }
    }
}

impl Drop for ProxyBody {
    fn drop(&mut self) {
        // An empty body (HEAD, 204, 304) may be dropped unread; that isn't the client leaving.
        let status = if self.is_end_stream() {
            self.status
        } else {
            CLIENT_CLOSED
        };
        self.finish(status);
    }
}

pub(super) fn traced(
    mut response: Response<ProxyBody>,
    trace: Option<&HeaderValue>,
) -> Response<ProxyBody> {
    if let Some(trace) = trace {
        response
            .headers_mut()
            .insert(X_MERIDIAN_TRACE, trace.clone());
    }
    response
}

/// Not logged: never proxied.
pub(super) fn not_found() -> Response<ProxyBody> {
    plain(StatusCode::NOT_FOUND, b"404 page not found\n")
}

/// Not logged: never proxied.
pub(super) fn bad_request() -> Response<ProxyBody> {
    plain(StatusCode::BAD_REQUEST, b"400 Bad Request\n")
}

fn plain(status: StatusCode, body: &'static [u8]) -> Response<ProxyBody> {
    let mut response = Response::new(ProxyBody::fixed(Some(Bytes::from_static(body))));
    *response.status_mut() = status;
    let headers = response.headers_mut();
    headers.insert(
        CONTENT_TYPE,
        HeaderValue::from_static("text/plain; charset=utf-8"),
    );
    headers.insert(
        HeaderName::from_static("x-content-type-options"),
        HeaderValue::from_static("nosniff"),
    );
    response
}
