//! Requests to ClickHouse's HTTP interface: a POST to `<url>/` with the
//! database, the settings and the parameters in the query string, the SQL
//! (or the rows) as the body, and the login in ClickHouse's own headers.
//! These go around the ready gate: the keeper and `connect` use them to make
//! a connection ready.

use bytes::Bytes;
use reqwest::{Response, StatusCode, Url};
use serde::Deserialize;
use serde::de::DeserializeOwned;

use super::{ClickHouseError, Client, Conn, Params};

/// The most of a read's answer taken into memory.
const MAX_ANSWER: usize = 64 << 20;
/// The most of a refusal's message kept: enough that the code name
/// ClickHouse ends its message with, such as `(TIMEOUT_EXCEEDED)`, which
/// the explorer answers by, survives a message that quotes a long query.
const MAX_MESSAGE: usize = 16 << 10;

/// What every read runs with: read-only, bounded in time, memory and rows,
/// and 64-bit integers as JSON numbers. A result past the row limit is
/// refused (`TOO_MANY_ROWS`) rather than cut, which would chart a part as
/// the whole; reads that mean to cap their rows say `LIMIT`. [`Limit::says`]
/// names the time and memory bounds to the person whose read hit them.
///
/// [`Limit::says`]: super::Limit::says
const READ_SETTINGS: [(&str, &str); 6] = [
    ("readonly", "2"),
    ("max_execution_time", "15"),
    ("max_memory_usage", "1073741824"),
    ("max_result_rows", "100000"),
    ("result_overflow_mode", "throw"),
    ("output_format_json_quote_64bit_integers", "0"),
];

/// What every request runs with: times are written and read as UTC
/// whatever ClickHouse's own time zone, since Meridian sends them without
/// one.
const SESSION_SETTINGS: [(&str, &str); 1] = [("session_timezone", "UTC")];

/// A `FORMAT JSON` answer: its rows, under `data`.
#[derive(Deserialize)]
struct Answer<T> {
    data: Vec<T>,
}

impl Client {
    /// Runs `sql` with the read settings and decodes its rows.
    pub(super) async fn read_rows<T: DeserializeOwned>(
        &self,
        conn: &Conn,
        sql: &str,
        params: &Params,
    ) -> Result<Vec<T>, ClickHouseError> {
        let body = format!("{}\nFORMAT JSON", sql.trim().trim_end_matches(';'));
        let settings = READ_SETTINGS
            .iter()
            .map(|(k, v)| ((*k).to_owned(), (*v).to_owned()));
        let response = self.post(conn, query(params).chain(settings), body).await?;
        let (bytes, cut) = read_limited(response, MAX_ANSWER).await?;
        if cut {
            return Err(ClickHouseError::TooLarge);
        }
        let answer: Answer<T> = serde_json::from_slice(&bytes).map_err(ClickHouseError::Decode)?;
        Ok(answer.data)
    }

    /// Runs a statement that returns no rows.
    pub(super) async fn run(
        &self,
        conn: &Conn,
        sql: &str,
        params: &Params,
    ) -> Result<(), ClickHouseError> {
        self.post(conn, query(params), sql.to_owned())
            .await
            .map(drop)
    }

    /// Inserts NDJSON rows into `table`, synchronously, deduplicated by
    /// `token`. Fields the table doesn't have are skipped, so a newer agent
    /// doesn't stop an older Meridian's storage.
    pub(super) async fn put_rows(
        &self,
        conn: &Conn,
        table: &str,
        token: &str,
        rows: Bytes,
    ) -> Result<(), ClickHouseError> {
        let settings = [
            ("query", format!("INSERT INTO {table} FORMAT JSONEachRow")),
            ("async_insert", "0".to_owned()),
            (
                "deduplicate_blocks_in_dependent_materialized_views",
                "1".to_owned(),
            ),
            ("insert_deduplication_token", token.to_owned()),
            ("input_format_skip_unknown_fields", "1".to_owned()),
        ];
        let pairs = settings.into_iter().map(|(k, v)| (k.to_owned(), v));
        self.post(conn, pairs, rows).await.map(drop)
    }

    /// Posts `body` and returns the answer once it is 200. A failure to
    /// reach ClickHouse, or a gateway's, says it is down; running out of
    /// time doesn't.
    async fn post(
        &self,
        conn: &Conn,
        pairs: impl Iterator<Item = (String, String)>,
        body: impl Into<reqwest::Body>,
    ) -> Result<Response, ClickHouseError> {
        let http = self.inner.http.as_ref().ok_or(ClickHouseError::NoClient)?;
        let mut url = Url::parse(&format!("{}/", conn.url.trim_end_matches('/')))
            .map_err(|_| ClickHouseError::BadUrl(conn.url.clone()))?;
        {
            let mut query = url.query_pairs_mut();
            if !conn.database.is_empty() {
                query.append_pair("database", &conn.database);
            }
            query.extend_pairs(SESSION_SETTINGS);
            query.extend_pairs(pairs);
        }
        let mut request = http.post(url).body(body);
        if !conn.user.is_empty() {
            request = request.header("X-ClickHouse-User", &conn.user);
        }
        if !conn.password.is_empty() {
            request = request.header("X-ClickHouse-Key", &conn.password);
        }
        // Without the URL: it carries the parameters, which may be what
        // someone searched for. A request that ran out of time reached a
        // ClickHouse that is slow, not down.
        let response = request.send().await.map_err(|e| {
            if e.is_timeout() {
                ClickHouseError::Timeout(e.without_url())
            } else {
                ClickHouseError::Unreachable(e.without_url())
            }
        })?;
        let status = response.status();
        if status == StatusCode::OK {
            return Ok(response);
        }
        if matches!(
            status,
            StatusCode::BAD_GATEWAY | StatusCode::SERVICE_UNAVAILABLE | StatusCode::GATEWAY_TIMEOUT
        ) {
            return Err(ClickHouseError::Gateway(status.as_u16()));
        }
        // A message cut at the limit is still the message; one that can't
        // be read is none.
        let message = read_limited(response, MAX_MESSAGE).await.map_or_else(
            |_| String::new(),
            |(bytes, _)| String::from_utf8_lossy(&bytes).trim().to_owned(),
        );
        Err(ClickHouseError::Refused {
            status: status.as_u16(),
            message,
        })
    }
}

/// The parameters as `param_<name>` pairs.
fn query(params: &Params) -> impl Iterator<Item = (String, String)> + '_ {
    params
        .iter()
        .map(|(name, value)| (format!("param_{name}"), value.clone()))
}

/// The answer's body, at most `limit` bytes of it, and whether there was
/// more.
async fn read_limited(
    mut response: Response,
    limit: usize,
) -> Result<(Vec<u8>, bool), ClickHouseError> {
    let mut out = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(ClickHouseError::Read)? {
        let room = limit - out.len();
        if chunk.len() > room {
            out.extend_from_slice(&chunk[..room]);
            return Ok((out, true));
        }
        out.extend_from_slice(&chunk);
    }
    Ok((out, false))
}
