//! One batch's way to Meridian: gzipped, posted under one batch id, and
//! retried until Meridian takes it, refuses it, or the agent stops.
//!
//! A 429, a 5xx or a network failure retries the same batch (so a retry
//! Meridian already took is a no-op) after `Retry-After` or a backoff of 1 s
//! doubling to a minute. A 401, 403 or 404 retries too: it is a setup
//! problem, not bad rows. Any other 4xx drops the batch and counts its
//! rows.

use std::fmt::Write as _;
use std::io::Write as _;
use std::time::Duration;

use flate2::Compression;
use flate2::write::GzEncoder;
use meridian_proto::agent::telemetry::{
    BATCH_HEADER, MACHINE_HEADER, NDJSON_CONTENT_TYPE, SKIPPED_HEADER, TELEMETRY_PATH, Table,
    TelemetryRefusal,
};
use reqwest::header::{CONTENT_ENCODING, CONTENT_TYPE, RETRY_AFTER};
use reqwest::{Method, StatusCode};
use tokio::sync::mpsc;
use tokio_util::sync::CancellationToken;
use url::Url;

use super::positions::Positions;
use super::shipper::{Event, Queued};
use crate::agent::backoff::retry_after;
use crate::agent::config::Config;
use crate::meridian::{self, Meridian, MeridianError, read_answer};
use crate::node::user_agent;
use crate::report::report;

const TELEMETRY_TIMEOUT: Duration = Duration::from_secs(30);
const BACKOFF_MIN: Duration = Duration::from_secs(1);
const BACKOFF_MAX: Duration = Duration::from_secs(60);

/// How a batch ended.
#[derive(Debug)]
pub enum Outcome {
    /// Meridian took it, skipping `skipped` rows as invalid.
    Taken { skipped: u64 },
    /// It can't be delivered: `rows` rows are lost.
    Refused { error: String, rows: u64 },
    /// The shutdown stopped it.
    Aborted,
}

/// What one attempt got back.
struct Answer {
    status: StatusCode,
    after: Duration,
    skipped: u64,
    /// `: <code>` from a refusal's body, or empty.
    detail: String,
}

/// Posts batches to `/agent/telemetry`.
#[derive(Debug)]
pub struct Sender {
    meridian: Meridian,
    endpoint: Url,
    machine: String,
}

impl Sender {
    pub fn new(config: &Config, server: &meridian::Config) -> Result<Self, MeridianError> {
        let meridian = Meridian::new(server, &user_agent(), Some(TELEMETRY_TIMEOUT))?;
        Ok(Self {
            endpoint: meridian.url(TELEMETRY_PATH)?,
            meridian,
            machine: config.machine_id.clone(),
        })
    }

    /// Delivers `batch` of `table`, reporting retries on `events`, until it
    /// is taken or refused or `abort` is cancelled. A batch Meridian took
    /// moves the positions its rows carry before anything else happens.
    pub async fn send(
        &self,
        table: Table,
        batch: Vec<Queued>,
        positions: &Positions,
        events: &mpsc::UnboundedSender<Event>,
        abort: &CancellationToken,
    ) -> Outcome {
        let rows = batch.len() as u64;
        let compressed = tokio::task::spawn_blocking(move || {
            let body = gzip(&batch);
            (batch, body)
        })
        .await;
        let (batch, body) = match compressed {
            Ok((batch, Ok(body))) => (batch, body),
            Ok((_, Err(err))) => {
                return Outcome::Refused {
                    error: format!("cannot compress a batch: {err}"),
                    rows,
                };
            }
            Err(err) => {
                return Outcome::Refused {
                    error: format!("cannot compress a batch: {err}"),
                    rows,
                };
            }
        };
        let id = batch_id();
        let mut backoff = BACKOFF_MIN;
        loop {
            let attempt = tokio::select! {
                // A batch Meridian answered is settled, even as the agent
                // stops.
                biased;
                attempt = self.post(table, &id, body.clone()) => attempt,
                () = abort.cancelled() => return Outcome::Aborted,
            };
            let error = match attempt {
                Ok(answer) if answer.status.is_success() => {
                    for row in &batch {
                        if let Some((container, at)) = &row.position {
                            positions.advance(container, *at);
                        }
                    }
                    return Outcome::Taken {
                        skipped: answer.skipped,
                    };
                }
                Ok(answer) if retries(answer.status) => {
                    let error = format!(
                        "Meridian answered {}{}",
                        answer.status.as_u16(),
                        answer.detail
                    );
                    (error, answer.after)
                }
                Ok(answer) => {
                    tracing::warn!(
                        table = %table,
                        rows,
                        status = answer.status.as_u16(),
                        detail = answer.detail.trim_start_matches(": "),
                        "telemetry: batch dropped"
                    );
                    return Outcome::Refused {
                        error: format!(
                            "Meridian refused a batch: {}{}",
                            answer.status.as_u16(),
                            answer.detail
                        ),
                        rows,
                    };
                }
                Err(err) => (format!("post telemetry: {}", report(&err)), Duration::ZERO),
            };
            let (error, after) = error;
            let wait = if after.is_zero() { backoff } else { after };
            backoff = (backoff * 2).min(BACKOFF_MAX);
            let _ = events.send(Event::Retrying { table, error });
            tokio::select! {
                () = abort.cancelled() => return Outcome::Aborted,
                () = tokio::time::sleep(wait) => {}
            }
        }
    }

    async fn post(&self, table: Table, id: &str, body: Vec<u8>) -> Result<Answer, reqwest::Error> {
        let mut url = self.endpoint.clone();
        url.query_pairs_mut().append_pair("table", table.as_str());
        let response = self
            .meridian
            .request_to(Method::POST, url)
            .header(CONTENT_ENCODING, "gzip")
            .header(CONTENT_TYPE, NDJSON_CONTENT_TYPE)
            .header(BATCH_HEADER, id)
            .header(MACHINE_HEADER, &self.machine)
            .body(body)
            .send()
            .await?;
        let status = response.status();
        let header = |name| {
            response
                .headers()
                .get(name)
                .and_then(|value| value.to_str().ok())
                .map(str::to_owned)
        };
        let after = retry_after(header(RETRY_AFTER.as_str()).as_deref());
        let skipped = header(SKIPPED_HEADER)
            .and_then(|skipped| skipped.trim().parse::<u64>().ok())
            .filter(|_| status.is_success())
            .unwrap_or(0);
        let raw = read_answer(response).await;
        let detail = if status.is_success() {
            String::new()
        } else {
            serde_json::from_slice::<TelemetryRefusal>(&raw)
                .map_or_else(|_| String::new(), |refusal| format!(": {}", refusal.code))
        };
        Ok(Answer {
            status,
            after,
            skipped,
            detail,
        })
    }
}

/// Statuses that keep the batch for another try: Meridian busy or down, or
/// set up wrong (a lapsed token, a host check, an old server), none of which
/// is the rows' fault.
fn retries(status: StatusCode) -> bool {
    status == StatusCode::TOO_MANY_REQUESTS
        || status.is_server_error()
        || matches!(
            status,
            StatusCode::UNAUTHORIZED | StatusCode::FORBIDDEN | StatusCode::NOT_FOUND
        )
}

fn gzip(rows: &[Queued]) -> std::io::Result<Vec<u8>> {
    let mut encoder = GzEncoder::new(Vec::new(), Compression::default());
    for row in rows {
        encoder.write_all(&row.line)?;
    }
    encoder.finish()
}

/// 16 random bytes in hex: Meridian's deduplication token, the same for
/// every attempt of one batch.
fn batch_id() -> String {
    let bytes: [u8; 16] = rand::random();
    bytes
        .iter()
        .fold(String::with_capacity(32), |mut id, byte| {
            let _ = write!(id, "{byte:02x}");
            id
        })
}
