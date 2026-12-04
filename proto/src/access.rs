//! The proxy's access log: one JSON object per proxied request, written by the proxy
//! on stdout and read back by the agent from the proxy's container logs.

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};

/// The `msg` of every request line. The agent finds request lines by the
/// literal `"msg":"Request"`, so lines are written compact.
pub const ACCESS_MSG: &str = "Request";

/// The `level` of every request line.
pub const ACCESS_LEVEL: &str = "INFO";

/// One proxied request. Fields serialize in this order.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct AccessLine {
    /// When the request finished: RFC 3339, nanoseconds, UTC.
    pub time: String,
    pub level: String,
    pub msg: String,
    /// The service the request was routed to, or `remote` when it went on
    /// to another node's proxy.
    pub service: String,
    /// The address the request was proxied to.
    pub target: String,
    /// The request's host, without a port.
    pub host: String,
    pub path: String,
    /// The raw query string, without the `?`.
    pub query: String,
    pub method: String,
    pub status: u16,
    /// How long the request took, in nanoseconds.
    pub duration: u64,
    /// The peer's IP address.
    pub remote_addr: String,
    /// The visitor's IP address: the peer's, unless a trusted proxy said
    /// otherwise.
    pub client_ip: String,
    /// Cloudflare's two-letter country, empty when unknown or untrusted.
    pub country: String,
    pub req_content_length: u64,
    /// Response body bytes actually written.
    pub resp_content_length: u64,
    pub user_agent: String,
    /// `HTTP/1.1` or `HTTP/2.0`.
    pub proto: String,
    /// `http` or `https`.
    pub scheme: String,
    /// Cloudflare's ray id, empty unless the request came through a trusted
    /// proxy.
    pub cf_ray: String,
    /// `req_<header>` for each header the service asked to log, present on
    /// this request: the name lowercased, with `-` as `_`.
    #[serde(flatten)]
    pub request_headers: BTreeMap<String, String>,
}
