//! Extractors whose failures answer as the frontend expects: a body, path or
//! query that can't be read is 400 "That request couldn't be read.", and a
//! handler that needs a user gets one or 401 "Not signed in.".
//!
//! Use these instead of axum's `Json`, `Path` and `Query`, whose rejections
//! are plain-text bodies of their own.

use std::convert::Infallible;
use std::future::ready;
use std::net::{IpAddr, SocketAddr};

use axum::extract::{
    ConnectInfo, FromRequest, FromRequestParts, OptionalFromRequestParts, Request,
};
use axum::http::request::Parts;
use serde::de::DeserializeOwned;

use super::error::ApiError;
use crate::auth::{Session, User};

/// The most an `/api` request body may be: 1 MiB.
pub const MAX_BODY: usize = 1 << 20;

/// The signed-in user and their session, which the gate resolved from the
/// cookie. As `SignedIn` it is required (401 without); as
/// `Option<SignedIn>` it is not, for the routes that answer signed out.
#[derive(Clone, Debug)]
pub struct SignedIn {
    pub user: User,
    pub session: Session,
}

impl<S: Send + Sync> FromRequestParts<S> for SignedIn {
    type Rejection = ApiError;

    fn from_request_parts(
        parts: &mut Parts,
        _: &S,
    ) -> impl Future<Output = Result<Self, Self::Rejection>> + Send {
        ready(
            parts
                .extensions
                .get::<Self>()
                .cloned()
                .ok_or(ApiError::NotSignedIn),
        )
    }
}

impl<S: Send + Sync> OptionalFromRequestParts<S> for SignedIn {
    type Rejection = Infallible;

    fn from_request_parts(
        parts: &mut Parts,
        _: &S,
    ) -> impl Future<Output = Result<Option<Self>, Self::Rejection>> + Send {
        ready(Ok(parts.extensions.get::<Self>().cloned()))
    }
}

/// A JSON request body. Every body the API takes is required: an empty or
/// unreadable one, or one over [`MAX_BODY`], is 400, and so is one with a
/// NUL (`\u0000`) in a string, which Postgres can't keep. Fields the type
/// doesn't name are ignored, and so is anything after the first JSON value.
#[derive(Clone, Debug)]
pub struct JsonBody<T>(pub T);

impl<S: Send + Sync, T: DeserializeOwned> FromRequest<S> for JsonBody<T> {
    type Rejection = ApiError;

    async fn from_request(request: Request, _: &S) -> Result<Self, Self::Rejection> {
        let bytes = axum::body::to_bytes(request.into_body(), MAX_BODY)
            .await
            .map_err(|_| ApiError::Unreadable)?;
        if has_nul(&bytes) {
            return Err(ApiError::Unreadable);
        }
        match serde_json::Deserializer::from_slice(&bytes)
            .into_iter::<T>()
            .next()
        {
            Some(Ok(value)) => Ok(Self(value)),
            _ => Err(ApiError::Unreadable),
        }
    }
}

/// Whether JSON text escapes a NUL (`\u0000`) in a string. JSON has
/// backslashes only in strings' escapes, so each one starts an escape.
fn has_nul(json: &[u8]) -> bool {
    let mut rest = json;
    while let Some(at) = rest.iter().position(|&b| b == b'\\') {
        let escape = &rest[at + 1..];
        if escape.starts_with(b"u0000") {
            return true;
        }
        // Past the escaped character, so `\\` doesn't start another.
        rest = escape.get(1..).unwrap_or_default();
    }
    false
}

/// Path parameters, such as `{id}`. One of the wrong type is 400.
#[derive(Clone, Debug)]
pub struct Path<T>(pub T);

impl<S: Send + Sync, T: DeserializeOwned + Send> FromRequestParts<S> for Path<T> {
    type Rejection = ApiError;

    async fn from_request_parts(parts: &mut Parts, state: &S) -> Result<Self, Self::Rejection> {
        <axum::extract::Path<T> as FromRequestParts<S>>::from_request_parts(parts, state)
            .await
            .map(|axum::extract::Path(value)| Self(value))
            .map_err(|_| ApiError::Unreadable)
    }
}

/// Query parameters. A missing required one, or one of the wrong type, is
/// 400.
#[derive(Clone, Debug)]
pub struct Query<T>(pub T);

impl<S: Send + Sync, T: DeserializeOwned> FromRequestParts<S> for Query<T> {
    type Rejection = ApiError;

    async fn from_request_parts(parts: &mut Parts, state: &S) -> Result<Self, Self::Rejection> {
        <axum::extract::Query<T> as FromRequestParts<S>>::from_request_parts(parts, state)
            .await
            .map(|axum::extract::Query(value)| Self(value))
            .map_err(|_| ApiError::Unreadable)
    }
}

/// The client's address, for rate limits: the last public address in the
/// chain of `X-Forwarded-For` hops and the peer, walking back from the peer,
/// so a client can't pick its own key by sending the header. Behind only
/// private hops it is the first forwarded address, else the peer.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ClientIp(pub String);

impl<S: Send + Sync> FromRequestParts<S> for ClientIp {
    type Rejection = Infallible;

    fn from_request_parts(
        parts: &mut Parts,
        _: &S,
    ) -> impl Future<Output = Result<Self, Self::Rejection>> + Send {
        ready(Ok(client_ip(parts)))
    }
}

/// [`ClientIp`]'s address, or empty when the request has none.
fn client_ip(parts: &Parts) -> ClientIp {
    let peer = parts
        .extensions
        .get::<ConnectInfo<SocketAddr>>()
        .map(|ConnectInfo(addr)| unmap(addr.ip()));
    let forwarded: Vec<IpAddr> = parts
        .headers
        .get_all("x-forwarded-for")
        .iter()
        .filter_map(|v| v.to_str().ok())
        .flat_map(|v| v.split(','))
        .filter_map(|hop| hop.trim().parse::<IpAddr>().ok())
        .map(unmap)
        .collect();
    let public = forwarded
        .iter()
        .copied()
        .chain(peer)
        .rev()
        .find(|addr| is_public(*addr));
    let chosen = public.or_else(|| forwarded.first().copied()).or(peer);
    ClientIp(chosen.map_or_else(String::new, |a| a.to_string()))
}

/// An IPv4 address mapped into IPv6 as the IPv4 address it is.
fn unmap(addr: IpAddr) -> IpAddr {
    match addr {
        IpAddr::V6(v6) => v6.to_ipv4_mapped().map_or(addr, IpAddr::V4),
        IpAddr::V4(_) => addr,
    }
}

/// Neither loopback, private nor link-local.
fn is_public(addr: IpAddr) -> bool {
    match addr {
        IpAddr::V4(v4) => !(v4.is_loopback() || v4.is_private() || v4.is_link_local()),
        IpAddr::V6(v6) => !(v6.is_loopback() || v6.is_unique_local() || v6.is_unicast_link_local()),
    }
}
