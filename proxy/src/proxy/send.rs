use std::sync::Arc;

use http::request::Parts;
use http::{Request, Response, StatusCode};
use hyper::body::Incoming;
use hyper_util::client::legacy::Error;

use super::body::Guard;
use super::headers::upstream_uri;
use super::route::Route;
use super::{Proxy, REMOTE_SERVICE};
use crate::table::Target;
use crate::upstream::Lent;
use meridian_proto::runtime::report;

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
            |target: &str, local: Option<&Target>, result: Result<Response<Incoming>, Error>| {
                // Notes on this node's own copy whether the request reached it.
                if let Some(local) = local {
                    match &result {
                        Err(err) if err.is_connect() => local.unreachable(),
                        _ => local.reached(),
                    }
                }
                result.inspect_err(|err| {
                    tracing::warn!(
                        service = route.service_name(),
                        target,
                        error = %report(err),
                        "proxy error",
                    );
                })
            };
        let (parts, body) = outgoing.into_parts();
        let again = route.fallback.as_ref().map(|_| head(&parts));
        let body = Lent::new(body);
        let kept = body.kept();
        let result = self.client.request(Request::from_parts(parts, body)).await;
        let err = match sent(&route.target, route.local_at(&route.target), result) {
            Ok(response) => return Ok(response),
            Err(err) => err,
        };
        let failed = StatusCode::BAD_GATEWAY;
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
        let result = self.client.request(again.map(|()| Lent::new(body))).await;
        sent(&fallback, local.as_deref(), result).map_err(|_| failed)
    }
}

fn head(parts: &Parts) -> Request<()> {
    let mut req = Request::new(());
    parts.method.clone_into(req.method_mut());
    *req.version_mut() = parts.version;
    parts.uri.clone_into(req.uri_mut());
    parts.headers.clone_into(req.headers_mut());
    req
}
