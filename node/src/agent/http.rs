//! The HTTP clients for Meridian's `/agent` endpoints.

use std::time::Duration;

use meridian_proto::pin::{self, Pin, TlsError};
use reqwest::redirect::Policy;

/// The most of an answer's body the agent reads.
pub const MAX_ANSWER: usize = 64 << 10;

#[derive(Debug, thiserror::Error)]
pub enum ClientError {
    #[error(transparent)]
    Tls(#[from] TlsError),
    #[error("setting up the HTTP client")]
    Build(#[source] reqwest::Error),
}

/// A client bounded by `timeout` per request, trusting the system roots or
/// only the pinned key. It never follows a redirect: that would send the
/// token to wherever the redirect points, and turn a POST into a GET. A
/// redirect is reported as the unexpected status it is.
pub fn client(pin: Option<Pin>, timeout: Duration) -> Result<reqwest::Client, ClientError> {
    reqwest::Client::builder()
        .use_preconfigured_tls(pin::client_config(pin)?)
        .user_agent(user_agent())
        .redirect(Policy::none())
        .timeout(timeout)
        .build()
        .map_err(ClientError::Build)
}

/// `meridian-node/<version>`, as the rest of meridian-node says.
pub fn user_agent() -> String {
    crate::node::user_agent()
}

/// Up to [`MAX_ANSWER`] bytes of `response`'s body; the rest is left unread,
/// and a body that breaks off is whatever arrived.
pub async fn read_answer(mut response: reqwest::Response) -> Vec<u8> {
    let mut body = Vec::new();
    while body.len() < MAX_ANSWER {
        match response.chunk().await {
            Ok(Some(chunk)) => {
                let room = MAX_ANSWER - body.len();
                body.extend_from_slice(&chunk[..chunk.len().min(room)]);
            }
            Ok(None) | Err(_) => break,
        }
    }
    body
}
