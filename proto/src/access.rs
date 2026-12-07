use serde::{Deserialize, Serialize};

/// The agent finds request lines by the literal `"msg":"Request"`, so lines are written compact.
pub const ACCESS_MSG: &str = "Request";

pub const ACCESS_LEVEL: &str = "INFO";

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct AccessLine {
    pub time: String,
    pub level: String,
    pub msg: String,
    /// `remote` when it went on to another node's proxy.
    pub service: String,
    pub target: String,
    pub host: String,
    pub path: String,
    pub query: String,
    pub method: String,
    pub status: u16,
    /// Nanoseconds.
    pub duration: u64,
    pub remote_addr: String,
    pub client_ip: String,
    pub country: String,
    pub req_content_length: u64,
    pub resp_content_length: u64,
    pub user_agent: String,
    pub proto: String,
    pub scheme: String,
    pub cf_ray: String,
    pub trace: String,
}
