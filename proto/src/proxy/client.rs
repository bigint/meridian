//! The control API's client side, used by meridian-node and the proxy's
//! CLI: one HTTP/1 connection over the Unix socket per call.

use std::io;
use std::net::IpAddr;
use std::path::PathBuf;

use bytes::Bytes;
use http::header::{CONTENT_TYPE, HOST};
use http::{Method, Request, StatusCode};
use http_body_util::{BodyExt as _, Full};
use hyper_util::rt::TokioIo;
use serde::Serialize;
use serde::de::DeserializeOwned;
use tokio::net::UnixStream;

use super::{DeployRequest, ErrorBody, Routes, Service};

#[derive(Debug, thiserror::Error)]
pub enum ControlError {
    /// The proxy refused the call; `message` is its reason, shown as is.
    #[error("{message}")]
    Server { status: StatusCode, message: String },
    #[error("{method} {path}: {status}")]
    Status {
        method: Method,
        path: String,
        status: StatusCode,
    },
    #[error("proxy control socket {}", socket.display())]
    Connect { socket: PathBuf, source: io::Error },
    #[error("proxy control socket")]
    Http(#[from] hyper::Error),
    #[error("build request")]
    Request(#[from] http::Error),
    #[error("encode request")]
    Encode(#[source] serde_json::Error),
    #[error("decode answer")]
    Decode(#[source] serde_json::Error),
}

#[derive(Debug, Clone)]
pub struct ControlClient {
    socket: PathBuf,
}

impl ControlClient {
    pub fn new(socket: PathBuf) -> Self {
        Self { socket }
    }

    /// Health-checks `req.target`, switches `name` to it, and drains the
    /// target it replaced.
    pub async fn deploy(&self, name: &str, req: &DeployRequest) -> Result<(), ControlError> {
        let path = format!("/services/{}", escape_segment(name));
        self.call(Method::PUT, &path, Some(req)).await.map(drop)
    }

    /// Stops routing `name`, and drains its target.
    pub async fn remove(&self, name: &str) -> Result<(), ControlError> {
        let path = format!("/services/{}", escape_segment(name));
        self.call::<()>(Method::DELETE, &path, None).await.map(drop)
    }

    /// Every routed service, sorted by name.
    pub async fn list(&self) -> Result<Vec<Service>, ControlError> {
        decode(&self.call::<()>(Method::GET, "/services", None).await?)
    }

    /// Replaces every remote route.
    pub async fn set_remote(&self, routes: &Routes) -> Result<(), ControlError> {
        self.call(Method::PUT, "/remote", Some(routes))
            .await
            .map(drop)
    }

    /// Every remote route.
    pub async fn remote(&self) -> Result<Routes, ControlError> {
        decode(&self.call::<()>(Method::GET, "/remote", None).await?)
    }

    /// Replaces the addresses whose forwarding headers the peer listener
    /// believes.
    pub async fn set_peers(&self, peers: &[IpAddr]) -> Result<(), ControlError> {
        self.call(Method::PUT, "/peers", Some(peers))
            .await
            .map(drop)
    }

    /// Replaces the node's region, its hop in each request's
    /// `X-Meridian-Trace`; empty for none.
    pub async fn set_region(&self, region: &str) -> Result<(), ControlError> {
        self.call(Method::PUT, "/region", Some(region))
            .await
            .map(drop)
    }

    /// Makes one call and returns the body of a 2xx answer.
    async fn call<T: Serialize + ?Sized>(
        &self,
        method: Method,
        path: &str,
        body: Option<&T>,
    ) -> Result<Bytes, ControlError> {
        let body = body
            .map(serde_json::to_vec)
            .transpose()
            .map_err(ControlError::Encode)?;
        let stream =
            UnixStream::connect(&self.socket)
                .await
                .map_err(|source| ControlError::Connect {
                    socket: self.socket.clone(),
                    source,
                })?;
        let (mut sender, connection) =
            hyper::client::conn::http1::handshake(TokioIo::new(stream)).await?;
        // The connection ends once `sender` is dropped after the answer.
        tokio::spawn(connection);

        let mut request = Request::builder()
            .method(method.clone())
            .uri(path)
            .header(HOST, "meridian-proxy");
        if body.is_some() {
            request = request.header(CONTENT_TYPE, "application/json");
        }
        let request = request.body(Full::new(Bytes::from(body.unwrap_or_default())))?;
        let response = sender.send_request(request).await?;
        let status = response.status();
        let bytes = response.into_body().collect().await?.to_bytes();
        if status.is_success() {
            return Ok(bytes);
        }
        match serde_json::from_slice::<ErrorBody>(&bytes) {
            Ok(ErrorBody { error }) if !error.is_empty() => Err(ControlError::Server {
                status,
                message: error,
            }),
            _ => Err(ControlError::Status {
                method,
                path: path.to_owned(),
                status,
            }),
        }
    }
}

fn decode<T: DeserializeOwned>(bytes: &Bytes) -> Result<T, ControlError> {
    serde_json::from_slice(bytes).map_err(ControlError::Decode)
}

/// Percent-encodes `segment` for one path segment, so the proxy can refuse a bad
/// name by name rather than the request failing to build.
fn escape_segment(segment: &str) -> String {
    const HEX: &[u8; 16] = b"0123456789ABCDEF";
    let mut out = String::with_capacity(segment.len());
    for byte in segment.bytes() {
        if byte.is_ascii_alphanumeric() || matches!(byte, b'-' | b'_' | b'.' | b'~') {
            out.push(char::from(byte));
        } else {
            out.push('%');
            out.push(char::from(HEX[usize::from(byte >> 4)]));
            out.push(char::from(HEX[usize::from(byte & 0x0f)]));
        }
    }
    out
}
