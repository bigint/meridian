use std::sync::Arc;
use std::time::Duration;

use http::request::Parts;
use http::{Request, Response, StatusCode};
use hyper::body::Incoming;

use super::body::Guard;
use super::headers::upstream_uri;
use super::route::Route;
use super::{Proxy, REMOTE_SERVICE, UpstreamBody};
use crate::table::Target;
use crate::upstream::{Lent, Progress, Saturated, StallBody};
use meridian_proto::runtime::report;

/// Counted from when the backend last took part of the request; generous for long polls and slow exports.
const UPSTREAM_RESPONSE_TIMEOUT: Duration = Duration::from_secs(300);
/// As nginx's `client_body_timeout`: a stalled upload is cut, a slow one never is.
const REQUEST_BODY_STALL_TIMEOUT: Duration = Duration::from_secs(60);

impl Proxy {
    /// Falls back only when the connect failed, so no body left yet.
    pub(super) async fn send(
        &self,
        outgoing: Request<Incoming>,
        route: &Route,
        host: &str,
        pending: &mut Guard,
    ) -> Result<Response<Incoming>, StatusCode> {
        let sent =
            |target: &str, local: Option<&Target>, result: Result<Response<Incoming>, Failure>| {
                // Notes on this node's own copy whether the request reached it.
                match (
                    local,
                    result
                        .as_ref()
                        .map_or_else(Failure::reached, |_| Some(true)),
                ) {
                    (Some(local), Some(true)) => local.reached(),
                    (Some(local), Some(false)) => local.unreachable(),
                    _ => {}
                }
                result.inspect_err(|err| {
                    tracing::warn!(
                        service = route.service_name(),
                        target,
                        error = %err,
                        "proxy error",
                    );
                })
            };
        let (parts, body) = outgoing.into_parts();
        let again = route.fallback.as_ref().map(|_| head(&parts));
        let body = Lent::new(body);
        let kept = body.kept();
        let progress = Progress::start();
        let first = Request::from_parts(parts, upstream_body(body, &progress));
        let result = self.request(first, &progress).await;
        let err = match sent(&route.target, route.local_at(&route.target), result) {
            Ok(response) => return Ok(response),
            Err(err) => err,
        };
        let failed = err.status(&progress);
        let (Some(fallback), Some(mut again)) =
            (&route.fallback, again.filter(|_| err.is_connect()))
        else {
            return Err(failed);
        };
        let Some(body) = kept.take() else {
            return Err(failed);
        };
        let (fallback, lease) = if route.local_at(fallback).is_some() {
            let Some((_, lease)) = self.table.acquire(host) else {
                return Err(failed);
            };
            (lease.target().addr().to_owned(), Some(lease))
        } else {
            (fallback.clone(), None)
        };
        match upstream_uri(again.uri(), &fallback) {
            Ok(uri) => *again.uri_mut() = uri,
            Err(err) => {
                tracing::warn!(target = fallback, error = %report(&err), "invalid target");
                return Err(failed);
            }
        }
        let local = lease.as_ref().map(|lease| Arc::clone(lease.target()));
        let service = if lease.is_some() {
            route.service_name()
        } else {
            REMOTE_SERVICE
        };
        pending.retarget(&fallback, service, lease);
        let progress = Progress::start();
        let retry = again.map(|()| upstream_body(Lent::new(body), &progress));
        let result = self.request(retry, &progress).await;
        sent(&fallback, local.as_deref(), result).map_err(|err| err.status(&progress))
    }

    async fn request(
        &self,
        req: Request<UpstreamBody>,
        progress: &Progress,
    ) -> Result<Response<Incoming>, Failure> {
        let response = self.client.request(req);
        tokio::pin!(response);
        loop {
            let deadline = progress.at() + UPSTREAM_RESPONSE_TIMEOUT;
            tokio::select! {
                response = &mut response => return response.map_err(Failure::Client),
                () = tokio::time::sleep_until(deadline) => {
                    if progress.at() + UPSTREAM_RESPONSE_TIMEOUT <= tokio::time::Instant::now() {
                        return Err(Failure::TimedOut);
                    }
                }
            }
        }
    }
}

enum Failure {
    Client(hyper_util::client::legacy::Error),
    TimedOut,
}

impl Failure {
    fn is_connect(&self) -> bool {
        matches!(self, Self::Client(err) if err.is_connect())
    }

    /// `None` when it only waited for a capped backend connection, which says nothing of the backend.
    fn reached(&self) -> Option<bool> {
        let Self::Client(err) = self else {
            return Some(true);
        };
        if !err.is_connect() {
            return Some(true);
        }
        let mut source = std::error::Error::source(err);
        while let Some(cause) = source {
            if cause.is::<Saturated>() {
                return None;
            }
            source = cause.source();
        }
        Some(false)
    }

    fn status(&self, progress: &Progress) -> StatusCode {
        match self {
            _ if progress.stalled() => StatusCode::REQUEST_TIMEOUT,
            Self::Client(_) => StatusCode::BAD_GATEWAY,
            Self::TimedOut => StatusCode::GATEWAY_TIMEOUT,
        }
    }
}

impl std::fmt::Display for Failure {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::Client(err) => f.write_str(&report(err)),
            Self::TimedOut => write!(
                f,
                "no response within {UPSTREAM_RESPONSE_TIMEOUT:?} of the request"
            ),
        }
    }
}

fn upstream_body(body: Lent<Incoming>, progress: &Progress) -> UpstreamBody {
    StallBody::new(body, REQUEST_BODY_STALL_TIMEOUT, progress.clone())
}

fn head(parts: &Parts) -> Request<()> {
    let mut req = Request::new(());
    parts.method.clone_into(req.method_mut());
    *req.version_mut() = parts.version;
    parts.uri.clone_into(req.uri_mut());
    parts.headers.clone_into(req.headers_mut());
    req
}
